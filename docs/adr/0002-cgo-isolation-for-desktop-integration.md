# ADR-0002：CGO 分层策略（形态 A 无 CGO / 形态 B 按平台 CGO）

- 状态：已接受
- 日期：2026-12-09
- 关联：ADR-0001

## 背景

桌面集成需要原生 API：

- Windows：托盘（Shell_NotifyIcon）、Toast、无控制台窗口链接标志；
- macOS：菜单栏（NSStatusItem）、bundle、codesign。

这些能力在 Go 生态中要么依赖 CGO（`getlantern/systray`），要么需 cgo + Objective-C 桥接。

## 决策

**双形态并列交付，CGO 作为形态开关而非项目开关**：

| 形态 | CGO | 桌面集成 | 可交叉编译 | 适用 |
|---|---|---|---|---|
| A（默认） | 0 | 无，纯 CLI/服务 | 是（任意 OS → 4 平台） | 服务器/容器/自动化/CI 冒烟 |
| B（增强） | 1 | 托盘 / 菜单栏 | 否（须目标平台本机） | 终端用户体验 |

编译期由构建标签决定实现：`//go:build windows`、`//go:build darwin && cgo`、兜底 `//go:build !windows && !(darwin && cgo)`（stub，等同形态 A）。

## 理由

- 保证"最坏情况下也能构建"：CGO 工具链缺失、交叉编译、CI 精简镜像都不会阻塞发布；
- 形态 A 是形态 B 的功能子集（仅缺 UI），验收用例可复用；
- 单二进制无 C 运行时依赖 → 干净系统可直接运行（UC-BLD-03 要求）。

## 后果

- 发布流水线需 windows + macos 两个 runner 产形态 B，另加一个 linux runner 产四平台形态 A；
- `go.sum` 会引入 systray 及其平台依赖，但仅形态 B 编译时参与链接；
- **禁止**把 CGO 依赖下沉到 `internal/`（会污染形态 A），只能存在于 `cmd/server/desktop_*` 与 `internal/platform`。

---

## 落地注记（2026-12-10，v1.19）

本 ADR 的**结论仍然有效**（桌面集成必须与业务代码隔离、且默认交付不依赖 CGO），但两处前提已被实现推翻：

1. **Windows 托盘不需要 CGO**。本轮改用 `syscall.NewLazyDLL` 直调 `user32`/`shell32`（`cmd/server/desktop_windows.go`），
   不再引 `getlantern/systray`。因此"形态 B 只能在 Windows 本机构建"的约束消失，
   `-tags desktop` 的 Windows 产物可在任意平台交叉编译，CI 也据此把桌面作业改成"两平台都 `CGO_ENABLED=0`"。
2. **Toast 取消**。`Shell_NotifyIcon` 的气泡在 Win10+ 已并入通知中心，自建 Toast 层（`go-toast/toast`）
   只增加依赖与失败面，收益接近零；托盘提示改用 `NIF_TIP` 文本。

CGO 仍然只留给 **macOS 菜单栏（AppKit/NSStatusItem）**——这部分需要 Objective-C 桥接，只能在 macOS 上编译，
因此一度**搁置**（见《设计文档》R-12）；v1.29.7 起该目录由 macOS CI 上 `CGO_ENABLED=1` 的构建 + 自检覆盖，`desktop_stub.go` 仍保证「没开 CGO 时」降级为形态 A 而不是构建失败，
这正是本 ADR 第二条要求的具体兑现。
