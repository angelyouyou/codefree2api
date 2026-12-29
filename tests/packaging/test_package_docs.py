#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""发布归档打包测试：CLI 归档必须携带离线《使用说明.txt》与《更新说明.txt》。

只调用 make-release.py 的 pack()，不编译二进制，验证 Windows zip 与 macOS tar.gz
两条归档路径都写入了两份随包文档且内容与 packaging/docs 源逐字节一致。
"""
import importlib.util
import os
import sys
import tarfile
import tempfile
import zipfile

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
DOCS = ("使用说明.txt", "更新说明.txt")
BINARY_NAME = "codefree2api-server"


def load_make_release():
    path = os.path.join(ROOT, "scripts", "release", "make-release.py")
    spec = importlib.util.spec_from_file_location("make_release_for_test", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def archive_members(path, target_os):
    if target_os == "windows":
        with zipfile.ZipFile(path) as bundle:
            return {info.filename: bundle.read(info.filename) for info in bundle.infolist()}
    members = {}
    with tarfile.open(path, "r:gz") as bundle:
        for info in bundle.getmembers():
            if info.isfile():
                members[info.name] = bundle.extractfile(info).read()
    return members


def main():
    module = load_make_release()
    with tempfile.TemporaryDirectory(prefix="cf2api-pack-docs-") as tmp:
        binary = os.path.join(tmp, BINARY_NAME)
        with open(binary, "wb") as handle:
            handle.write(b"fake-binary-for-pack-test")
        docs = [(name, os.path.join(ROOT, "packaging", "docs", name)) for name in DOCS]
        expected = {name: open(path, "rb").read() for name, path in docs}
        for target_os, arch in (("windows", "amd64"), ("darwin", "arm64")):
            out = os.path.join(tmp, target_os)
            os.makedirs(out, exist_ok=True)
            archive, inner = module.pack("9.9.9", target_os, arch, binary, docs, out)
            members = archive_members(archive, target_os)
            prefix = os.path.basename(archive).rsplit(".tar.gz", 1)[0]
            if target_os == "windows":
                prefix = os.path.basename(archive).rsplit(".zip", 1)[0]
            if f"{prefix}/{inner}" not in members:
                raise AssertionError(f"{archive} 缺少二进制 {inner}")
            for name, content in expected.items():
                key = f"{prefix}/{name}"
                if members.get(key) != content:
                    raise AssertionError(f"{archive} 缺少或篡改了 {name}")
    print("✓ 发布归档随包文档测试通过（zip + tar.gz：%s）" % "、".join(DOCS))
    return 0


if __name__ == "__main__":
    sys.exit(main())
