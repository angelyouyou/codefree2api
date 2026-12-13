# -*- coding: utf-8 -*-
"""把迁移清单里的别名目标改成一个不存在的模型名（负向对照用）。

跨平台迁移的 9 项断言如果永远全绿，那它什么都没判。CI 的负向对照是：
用本脚本篡改一份清单 → 导入**必须**失败（`check-migration.py --import --expect-fail`）。

单独成文件而不是在 workflow 里写 `python -c`：多行字符串塞进 YAML 块标量里既不好读，
也容易被 `run: |` 的缩进规则咬到（本项目已经踩过一次）。
"""
import argparse
import json
import sys


def main():
    parser = argparse.ArgumentParser(description="篡改迁移清单（负向对照）")
    parser.add_argument("manifest", help="清单路径（<fixture>.tar.gz.json）")
    parser.add_argument("--target", default="definitely-not-a-model", help="改成的别名目标")
    args = parser.parse_args()

    with open(args.manifest, encoding="utf-8") as handle:
        manifest = json.load(handle)
    alias = manifest.setdefault("alias", {})
    before = alias.get("target")
    alias["target"] = args.target
    with open(args.manifest, "w", encoding="utf-8", newline="\n") as handle:
        json.dump(manifest, handle, ensure_ascii=False, indent=2)
        handle.write("\n")
    print("清单已篡改：alias.target %s → %s" % (before, args.target))

    if before == args.target:
        print("篡改前后相同，负向对照没有意义", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
