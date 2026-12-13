# 部署脚本

两种形态，按场景选一种即可：

| 场景 | 用哪个 | 说明 |
| --- | --- | --- |
| Windows 桌面用户 | `packaging/windows/package.ps1` 产出的 zip | 内含带托盘的 exe；自启用包里 `install-autostart.cmd` 或托盘菜单 |
| macOS 桌面用户 | `packaging/macos/bundle.sh` 产出的 `.app` | 双击启动并打开控制台；自启用 `deploy/macos/install-autostart.sh` |

> **Linux 不在交付范围**（ADR-0005）：曾经放在这里的 `linux/codefree2api.service` 已删除。
> 它会让人以为"Linux 有官方部署方式"，而实际上没有打包、没有门禁、没有真机验收。
> Linux 上 `platform.DataDir` 会直接拒绝启动并说明原因。

## 为什么这些脚本都很薄

自启配置（launchd plist / Windows 计划任务参数）由**程序自己生成**：

- `codefree2api-server -print-autostart plist|schtasks|status`：打印将要写入的配置或当前状态；
- `codefree2api-server -apply-autostart on|off`：直接执行开关。

托盘菜单里的"开机自动启动"走的是同一份代码。脚本再抄一份 XML/参数出来，改一处漏一处
就会得到"菜单里显示已开启、系统里却什么都没注册"这种最难查的故障。所以部署脚本只负责
摆放文件、调用二进制、以及在 macOS 上多做一步 `launchctl load`。

## Windows 自启的两条路径

1. 计划任务（`schtasks /Create /SC ONLOGON`）：随登录启动，便于集中管理；
2. 当前用户"启动"文件夹里的 `codefree2api.cmd`：**不需要任何权限**。

程序先尝试 1，被系统拒绝（受管机器上常见的 `Access is denied`）时自动退到 2，并在
stderr 留一行说明。`-print-autostart status` 对两条路径一起判断。

## macOS 现状

macOS 端已有菜单栏图标（形态 B 已实现，见《设计文档》§9.3；用 `CGO_ENABLED=1 -tags desktop` 构建才有），因此：
启停用 `.app/Contents/MacOS/stop`，控制台用浏览器打开，自启用本目录脚本。
