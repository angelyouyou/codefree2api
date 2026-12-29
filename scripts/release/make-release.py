# -*- coding: utf-8 -*-
"""发布打包：四平台二进制 → 压缩包 → checksums.txt，并把校验结果当真跑一遍。

`make build-all` 产出的是散落的二进制，用户拿到手还得自己认哪个能跑。发布要解决三件事：

1. **命名可读**：`codefree2api_<版本>_windows_amd64.zip`，而不是 `dist/bin/windows-amd64/server.exe`；
2. **归档内自带说明**：包内放 README，避免用户对着一个 exe 猜怎么用；
3. **可校验**：`checksums.txt` 用 `sha256sum -c` / `shasum -a 256 -c` 都能验，且**四平台条目齐全**
   （`TC-BLD-05` 的验收条件就是"sha256 与制品一致、四平台条目齐全"）。

最后一步不是"写完就完事"：脚本会把每个归档**重新打开、解出二进制、重算 sha256**，再独立解析
`checksums.txt` 复核一遍，任何不一致都让脚本以非零退出——否则发布页上的摘要就是自说自话。

用法：
    python3 scripts/release/make-release.py --version 1.34.0
    python3 scripts/release/make-release.py --version 1.34.0 --out dist/release
"""
import argparse
import gzip
import hashlib
import importlib.util
import json
import os
import pathlib
import shutil
import sys
import tarfile
import tempfile
import zipfile

# 脚本位于 scripts/<子目录>/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT

# 目标矩阵与《设计文档》§11.1 一致；扩展名决定归档格式。
TARGETS = [
    (goos, arch, layout.server_name(goos))
    for goos, arch in (("windows", "amd64"), ("windows", "arm64"),
                       ("darwin", "amd64"), ("darwin", "arm64"))
]


def load_build_matrix():
    """复用 build-matrix.py 的构建与摘要逻辑，避免两套构建参数漂移。"""
    path = os.path.join(ROOT, "scripts", "build", "build-matrix.py")
    spec = importlib.util.spec_from_file_location("build_matrix", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def sha256_file(path):
    """计算文件摘要（与 `sha256sum` 同定义）。"""
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def os_label(target_os):
    """制品名里的 OS 标签：对外统一 macos，不用 Go 的 darwin 混着写。"""
    return "macos" if target_os == "darwin" else target_os


def archive_name(version, target_os, arch):
    """发布包命名：`codefree2api_<ver>_<os>_<arch>.<ext>`（下划线分隔，见 workspace-layout §2）。"""
    ext = "zip" if target_os == "windows" else "tar.gz"
    return f"{layout.artifact_prefix()}_{version}_{os_label(target_os)}_{arch}.{ext}"


def pack(version, target_os, arch, binary, docs, out_dir):
    """打一个发布包，返回 (归档路径, 包内二进制名)。

    docs 是随包文档列表 [(包内相对路径, 源文件)]：README.md（项目说明，指向仓库）
    + 快速开始.txt（平台专属，离线可读、无死链）。


    时间戳全部钉死：同一份二进制打两次必须得到同一个 sha256，否则 `checksums.txt` 没法自证
    （之前 zip 用条目 mtime、tar.gz 用文件 mtime，重复打包字节每次都不同）。
    zip 能表示的最早时间是 1980-01-01，tar 用 0（Unix epoch），gzip 头也写 0。
    """
    stem = f"{layout.artifact_prefix()}_{version}_{os_label(target_os)}_{arch}"
    inner = os.path.basename(binary)
    dest = os.path.join(out_dir, archive_name(version, target_os, arch))
    members = [(f"{stem}/{inner}", binary, 0o755)]
    for name, path in docs:
        # 脚本必须带可执行位，否则解压后要手工 chmod，等于"随包发了但跑不起来"。
        mode = 0o755 if name.endswith(".sh") else 0o644
        members.append((f"{stem}/{name}", path, mode))
    members = tuple(members)
    if target_os == "windows":
        with zipfile.ZipFile(dest, "w", compression=zipfile.ZIP_DEFLATED) as bundle:
            for name, path, mode in members:
                info = zipfile.ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0))
                # Windows 不看权限位，但别的平台解压时要能直接执行；按可执行位写入更稳。
                info.external_attr = (mode << 16) | 0x20
                info.compress_type = zipfile.ZIP_DEFLATED
                with open(path, "rb") as handle:
                    bundle.writestr(info, handle.read())
    else:
        raw = open(dest, "wb")
        try:
            gz = gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0, compresslevel=9)
            try:
                with tarfile.open(fileobj=gz, mode="w") as bundle:
                    for name, path, mode in members:
                        info = bundle.gettarinfo(path, name)
                        info.mode = mode
                        info.uid = info.gid = 0
                        info.uname = info.gname = "root"
                        info.mtime = 0
                        with open(path, "rb") as handle:
                            bundle.addfile(info, handle)
            finally:
                gz.close()
        finally:
            raw.close()
    return dest, inner


def extract_binary(archive_path, inner_name):
    """从归档里解出二进制字节，用于"打完再验"（不信任自己刚写的文件）。"""
    with tempfile.TemporaryDirectory() as tmp:
        if archive_path.endswith(".zip"):
            with zipfile.ZipFile(archive_path) as bundle:
                member = next(name for name in bundle.namelist() if name.endswith("/" + inner_name))
                return bundle.read(member)
        with tarfile.open(archive_path, "r:gz") as bundle:
            member = next(item for item in bundle.getmembers() if item.name.endswith("/" + inner_name))
            return bundle.extractfile(member).read()


def verify_checksums(checksums_path, out_dir):
    """独立解析 checksums.txt 并逐个复核，返回问题列表（空表示全对）。"""
    problems = []
    seen = 0
    with open(checksums_path, encoding="utf-8") as handle:
        for line in handle:
            line = line.strip()
            if not line:
                continue
            digest, _, name = line.partition("  ")
            path = os.path.join(out_dir, name)
            if not os.path.exists(path):
                problems.append(f"checksums.txt 指向不存在的文件：{name}")
                continue
            actual = sha256_file(path)
            if actual != digest:
                problems.append(f"{name} 摘要不符：登记 {digest[:12]} 实际 {actual[:12]}")
            seen += 1
    return seen, problems


def main():
    parser = argparse.ArgumentParser(description="四平台发布打包 + checksums")
    parser.add_argument("--version", required=True, help="发布版本号（写入制品与文件名）")
    parser.add_argument("--go", help="go 可执行文件路径（默认用 PATH）")
    parser.add_argument("--out", default=layout.OUT, help="输出目录（默认 dist/release）")
    args = parser.parse_args()

    bm = load_build_matrix()
    go = bm.go_binary(args.go)
    out_dir = os.path.abspath(args.out)
    os.makedirs(out_dir, exist_ok=True)

    readme = os.path.join(ROOT, "README.md")
    if not os.path.exists(readme):
        raise SystemExit("仓库根缺少 README.md，发布包需要随包说明")
    # 平台专属快速开始：CLI 归档里必须有"离线、无死链"的安装说明，
    # 只有 README.md（指向仓库里的 docs/）对拿到 tar.gz 的人没用。
    quickstart = {
        "windows": os.path.join(ROOT, "packaging", "quickstart", "cli-windows.txt"),
        "darwin": os.path.join(ROOT, "packaging", "quickstart", "cli-macos.txt"),
    }
    # macOS 的 `-apply-autostart on|off` 已由 autostart_darwin.go 落地（写 plist + launchctl），
    # 归档仍附脚本，作为不记命令、或用无该子命令的旧构建时的显式入口。
    autostart_scripts = {
        "darwin": [
            ("install-autostart.sh", os.path.join(ROOT, "deploy", "macos", "install-autostart.sh")),
            ("uninstall-autostart.sh", os.path.join(ROOT, "deploy", "macos", "uninstall-autostart.sh")),
        ],
    }
    package_docs = []
    for name in ("使用说明.txt", "更新说明.txt"):
        path = os.path.join(ROOT, "packaging", "docs", name)
        if not os.path.exists(path) or not pathlib.Path(path).read_text(encoding="utf-8").strip():
            raise SystemExit(f"缺少随包离线文档：{path}（先运行 make sync-docs）")
        package_docs.append((name, path))
    for target_os, path in quickstart.items():
        if not os.path.exists(path):
            raise SystemExit(f"缺少 {target_os} 的快速开始文件：{path}")
        # 随包说明里的版本不能写死：以前文本固定写 1.9.0，归档却按 VERSION 命名，用户看到的
        # 安装说明与文件名对不上。统一用 {version} 占位，打包时替换。
        if "{version}" not in pathlib.Path(path).read_text(encoding="utf-8"):
            raise SystemExit(f"{path} 缺少 {{version}} 占位，随包说明会把版本写死")

    manifest = {"version": args.version, "go": bm.run([go, "version"]).stdout.strip(), "files": []}
    print(f"Go：{manifest['go']}")
    for target_os, arch, name in TARGETS:
        binary = bm.build_target(go, target_os, arch, name, args.version)
        rendered = pathlib.Path(quickstart[target_os]).read_text(encoding="utf-8").replace(
            "{version}", args.version)
        quickstart_tmp = os.path.join(tempfile.gettempdir(), f"codefree2api-qs-{target_os}.txt")
        with open(quickstart_tmp, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(rendered)
        docs = [("README.md", readme), ("快速开始.txt", quickstart_tmp), *package_docs]
        docs += autostart_scripts.get(target_os, [])
        archive, inner = pack(args.version, target_os, arch, binary, docs, out_dir)
        payload = extract_binary(archive, inner)
        inner_digest = hashlib.sha256(payload).hexdigest()
        binary_digest = sha256_file(binary)
        if inner_digest != binary_digest:
            raise SystemExit(f"{os.path.basename(archive)} 内二进制与构建制品不一致")
        manifest["files"].append({
            "archive": os.path.basename(archive),
            "archive_sha256": sha256_file(archive),
            "binary": inner,
            "binary_sha256": binary_digest,
            "bytes": os.path.getsize(archive),
            "target": f"{target_os}/{arch}",
        })
        print(f"  打包 {os.path.basename(archive):<44} {os.path.getsize(archive):>9} B  "
              f"binsha={binary_digest[:12]}")

    # checksums.txt 覆盖 out 目录里的**全部**发布物：四平台 CLI 归档之外，
    # 可能还有 DMG、Windows 桌面 zip、安装包（由 bundle.sh / package.ps1 产出）。
    # 只列四平台会让「发布页上有一条校验不到的文件」长期存在。
    entries = [(item["archive"], item["archive_sha256"]) for item in manifest["files"]]
    known = {name for name, _ in entries}
    extras = []
    for name in sorted(os.listdir(out_dir)):
        if name in known or name in ("checksums.txt", "manifest.json") or name.endswith(".sha256"):
            continue
        if not name.endswith((".zip", ".tar.gz", ".dmg", ".exe", ".msi", ".pkg")):
            continue
        extras.append((name, sha256_file(os.path.join(out_dir, name))))
    if extras:
        manifest["extras"] = [{"file": name, "sha256": digest} for name, digest in extras]
    entries = sorted(entries + extras)
    checksums = os.path.join(out_dir, "checksums.txt")
    with open(checksums, "w", encoding="utf-8", newline="\n") as handle:
        for name, digest in entries:
            handle.write(f"{digest}  {name}\n")
    manifest_path = os.path.join(out_dir, "manifest.json")
    with open(manifest_path, "w", encoding="utf-8", newline="\n") as handle:
        json.dump(manifest, handle, ensure_ascii=False, indent=2)
        handle.write("\n")

    count, problems = verify_checksums(checksums, out_dir)
    expected = len(entries)
    if count != expected:
        problems.append(f"checksums.txt 只有 {count} 条，期望 {expected} 条（四平台 + 其它发布物）")
    # 反向自检：篡改一个字节必须被验出，避免"校验逻辑永远通过"。
    scratch = tempfile.mkdtemp(prefix="cf-release-neg-")
    try:
        clone = os.path.join(scratch, os.path.basename(checksums))
        shutil.copy2(checksums, clone)
        victim = os.path.join(scratch, manifest["files"][0]["archive"])
        shutil.copy2(os.path.join(out_dir, manifest["files"][0]["archive"]), victim)
        with open(victim, "ab") as handle:
            handle.write(b"\x00")
        _, neg_problems = verify_checksums(clone, scratch)
        if not neg_problems:
            problems.append("反向自检失败：篡改后的归档没有被 checksums 校验发现")
    finally:
        shutil.rmtree(scratch, ignore_errors=True)

    print(f"\nchecksums.txt：{count} 条；manifest.json：{len(manifest['files'])} 项")
    if problems:
        print("失败项：")
        for item in problems:
            print(f"  ✗ {item}")
        return 1
    print(f"✓ 发布包与摘要校验通过（{out_dir}）")
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
