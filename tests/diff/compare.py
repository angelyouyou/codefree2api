# -*- coding: utf-8 -*-
"""对比"原版"与"重写版"的同名请求结果，只对契约负责。

比较策略（对应《设计与实现文档》§18.3）：

- ``same``：状态码、响应体类别（JSON/HTML/文本）、JSON 键集合、以及 ``fields`` 列出的
  取值必须一致；错误文案不在比较范围内（我们做了中文本地化，这是有意的差异）。
- ``diverged``：已登记的差异。必须与 ``expected.json`` 里写死的 ``ref_status`` /
  ``ours_status`` 相符，否则视为"差异漂移"——既防止把新差异当理所当然，也防止
  原版行为变了而我们没发现。

只要出现一处非预期差异就以非零码退出，供 CI 与本地 ``make diff-test`` 使用。
"""
import argparse
import json
import sys

# 媒体类型只比到分号前：`application/json; charset=utf-8` 与 `application/json`
# 是同一个媒体类型，charset 是我们的有意差异（不改变客户端解析）。
def media_type(value: str) -> str:
    return (value or "").split(";")[0].strip().lower()


def body_kind(case: dict) -> str:
    body = case.get("body") or {}
    return body.get("kind") or "none"


def json_value(case: dict):
    body = case.get("body") or {}
    return body.get("value")


def resolve(value, path: str):
    """按 ``a.b.c`` 取值；缺失返回 ``_MISSING``。"""
    current = value
    for part in path.split("."):
        if isinstance(current, dict) and part in current:
            current = current[part]
        elif isinstance(current, list) and part.isdigit() and int(part) < len(current):
            current = current[int(part)]
        else:
            return _MISSING
    return current


class _Missing:
    def __repr__(self) -> str:
        return "<缺失>"


_MISSING = _Missing()


def _matches(segments: tuple, pattern: str) -> bool:
    """按路径段做通配匹配：``aliases.*`` 命中 ``aliases.gpt-5.6-sol``。

    按"段"而不是按字符串匹配：别名键里本身可能带点（``gpt-5.6-sol``），
    用字符串切分会把一个键拆成多段，通配就失效了。
    """
    pattern_parts = pattern.split(".")
    if len(segments) != len(pattern_parts):
        return False
    return all(q == "*" or p == q for p, q in zip(segments, pattern_parts))


def key_paths(value, segments=(), ignore=(), display="") -> set:
    """收集 JSON 的"结构签名"：所有对象键的路径（数组只记 ``[]``）。

    ``ignore`` 里的通配路径整棵跳过：别名表的**键名本身是用户数据**，两边预置不同，
    但"它必须是个对象"这一层仍然要被结构检查覆盖。
    """
    paths = set()
    if isinstance(value, dict):
        for key, item in value.items():
            child_segments = segments + (key,)
            child_display = f"{display}.{key}" if display else key
            if any(_matches(child_segments, pattern) for pattern in ignore):
                continue
            paths.add(child_display)
            paths |= key_paths(item, child_segments, ignore, child_display)
    elif isinstance(value, list):
        for item in value:
            paths |= key_paths(item, segments + ("[]",), ignore, f"{display}[]")
    return paths

def compare_case(name: str, ref: dict, ours: dict, spec: dict) -> tuple:
    """返回 ``(状态, 说明)``；状态取 ``OK`` / ``DIVERGED`` / ``DIFF``。"""
    mode = spec.get("mode", "same")
    if mode == "diverged":
        problems = []
        if "ref_status" in spec and ref.get("status") != spec["ref_status"]:
            problems.append(f"原版状态码漂移：期望 {spec['ref_status']}，实际 {ref.get('status')}")
        if "ours_status" in spec and ours.get("status") != spec["ours_status"]:
            problems.append(f"我们的状态码漂移：期望 {spec['ours_status']}，实际 {ours.get('status')}")
        for path, want in (spec.get("ours_fields") or {}).items():
            got = resolve(json_value(ours), path)
            if got != want:
                problems.append(f"我们的 {path} 期望 {want!r}，实际 {got!r}")
        if problems:
            return "DIFF", "；".join(problems)
        return "DIVERGED", spec.get("reason", "")

    problems = []
    if ref.get("status") != ours.get("status"):
        problems.append(f"状态码 {ref.get('status')} != {ours.get('status')}")
    if media_type(ref.get("content_type", "")) != media_type(ours.get("content_type", "")):
        problems.append(f"媒体类型 {ref.get('content_type')} != {ours.get('content_type')}")
    if body_kind(ref) != body_kind(ours):
        problems.append(f"响应体类别 {body_kind(ref)} != {body_kind(ours)}")
    elif body_kind(ref) == "json":
        ref_json, ours_json = json_value(ref), json_value(ours)
        ignore = tuple(spec.get("ignore_key_patterns") or ())
        ref_paths = key_paths(ref_json, ignore=ignore)
        ours_paths = key_paths(ours_json, ignore=ignore)
        # 数组元素个数不比较（一边空列表、一边有数据是目录差异），只比"结构路径"。
        if ref_paths != ours_paths:
            missing = sorted(ref_paths - ours_paths)
            extra = sorted(ours_paths - ref_paths)
            if missing:
                problems.append(f"缺少键 {missing}")
            if extra:
                problems.append(f"多出键 {extra}")
        for path in spec.get("fields") or []:
            ref_value = resolve(ref_json, path)
            ours_value = resolve(ours_json, path)
            if ref_value != ours_value:
                problems.append(f"{path} {ref_value!r} != {ours_value!r}")
        for path in spec.get("not_null") or []:
            if resolve(ours_json, path) is not None:
                problems.append(f"{path} 应为 null")
    if problems:
        return "DIFF", "；".join(problems)
    return "OK", ""


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("ref", help="原版探测结果 JSON")
    parser.add_argument("ours", help="重写版探测结果 JSON")
    parser.add_argument("--expected", default="expected.json", help="差异白名单")
    args = parser.parse_args()

    with open(args.ref, encoding="utf-8") as handle:
        ref = json.load(handle)
    with open(args.ours, encoding="utf-8") as handle:
        ours = json.load(handle)
    with open(args.expected, encoding="utf-8") as handle:
        expected = json.load(handle)["cases"]

    rows = []
    failures = 0
    for name in sorted(ref):
        if name not in ours:
            rows.append((name, "DIFF", "重写版缺少该用例"))
            failures += 1
            continue
        status, note = compare_case(name, ref[name], ours[name], expected.get(name, {}))
        if status == "DIFF":
            failures += 1
        rows.append((name, status, note))

    unknown = sorted(set(ours) - set(ref))
    for name in unknown:
        rows.append((name, "DIFF", "原版结果里没有该用例"))
        failures += 1

    width = max(len(row[0]) for row in rows) if rows else 10
    for name, status, note in rows:
        marker = {"OK": "  OK  ", "DIVERGED": " 差异 ", "DIFF": " 失败 "}[status]
        print(f"[{marker}] {name.ljust(width)} {note}")
    print()
    print(f"共 {len(rows)} 个用例：OK {sum(1 for r in rows if r[1] == 'OK')}，"
          f"已登记差异 {sum(1 for r in rows if r[1] == 'DIVERGED')}，"
          f"非预期差异 {failures}")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
