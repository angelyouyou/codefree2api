# ADR-0005：Linux 不交付，CI 撤回 ubuntu runner

- 状态：已接受
- 日期：2026-12-13
- 关联：ADR-0001（双平台单代码库）

## 背景

项目从第一天起只发布两个平台的产物：Windows（amd64/arm64）与 macOS（amd64/arm64/universal）。
但仓库里长期散落着一批"Linux 看起来也能用"的残留：

- Linux CLI 形态**确实能** `CGO_ENABLED=0 GOOS=linux go build` 出一个静态 ELF，数据目录按 XDG 解析，
  单实例锁走 flock，`internal/platform` 有 `datadir_linux.go`；
- `deploy/linux/codefree2api.service` 是一份带安全加固的 systemd 单元；
- `internal/desktop/firewall.go` 有 `case "linux"` 的 ufw 文案；
- CI 的 `guard`、`parity`、`release`、`console`、`platform-isolation` 作业跑在 `ubuntu-latest`，
  `build` 矩阵也有 ubuntu 一档。

这些残留合起来会产生一个明确的错觉：**"Linux 是支持矩阵里的一员"**。而事实上它没有发布包、
没有安装脚本、没有桌面外壳、没有真机验收，ufw 文案从未被执行过，CI 里的 ubuntu 作业也
只在跑与平台无关的检查——真正的 Linux 运行时行为一次都没验过。

一个"能编译、能跑起来、但没人验过"的平台，比一个明确拒绝启动的平台更危险：用户会把它
当生产入口，出问题时我们既没有产物可复现，也没有验收记录可回溯。

## 决策

1. **交付范围收敛为 Windows 与 macOS**，Linux 全形态（CLI 与桌面）都不交付；
2. **删除 Linux 平台实现**：`platform/datadir_linux.go`；`singleton_unix*.go` 收窄为
   `singleton_darwin*.go`（`//go:build darwin`）；`singleton_other.go` 的构建标签改为
   `!windows && !darwin`，明确报"不支持"；
3. **删除 Linux 部署与文案**：`deploy/linux/`、`firewall.go` 的 ufw 分支及其测试与横幅断言、
   `-print-firewall-command` 的错误文案（"三份命令" → "两份"）；
4. **CI 撤回 ubuntu**：`guard` / `parity` / `release` / `console` / `platform-isolation`
   全部改用 `macos-latest`，`build` 矩阵只保留 `windows-latest, macos-latest`，
   长跑（soak）步骤的判据从 `runner.os == 'Linux'` 改为 `macOS`；
5. **代码仍可在 Linux 上编译，但启动即拒绝**：`platform.DataDir()` 在非 Windows/macOS 上返回
   `ErrUnsupportedPlatform`，`cmd/server` 打印"当前操作系统不在交付范围内"并以配置错误退出；
6. **文档与脚本同步**：`README`、设计文档 §1.3/§4.3/§11/§18.10、《安装指南》§9、
   `scripts/ci.py`（在 Linux 上以退出码 2 拒绝运行）、`scripts/gates/check-platform-parity.py`
   （不再把 linux/ubuntu 归一为对拍平台）。

## 理由

- **诚实优先**：UC 覆盖、发布归档、真机验收三件事 Linux 一件都没有；把它留在矩阵里，
  等于让"矩阵有 3 行"冒充"验过 3 个平台"。
- **失败要失败在明处**：编译期报错会让 `go build ./...`、依赖图检查、第三方打包脚本
  在非交付平台上变成一堆"文件缺失"噪音，且掩盖真正的问题；运行时一条明确的
  `ErrUnsupportedPlatform` 既保住了工具链的可遍历性，又把拒绝原因说清楚。
- **CI 时间与信号**：ubuntu 作业里跑的都是平台无关检查，迁到 macOS/Windows 后信号不变，
  但"Linux 也在 CI 里"这条暗示消失。
- **可逆**：真要恢复 Linux，需要恢复的是一份明确的清单（见下），而不是靠考古散落的
  `case "linux"`。

## 后果

**好处**

- 交付声明与实际产物一致：两平台 × 两架构，四份归档；
- 少三处只在文档里存在的"支持"（systemd、ufw、XDG 数据目录）；
- `platformSupported()` + `TestPlatformSupportedOnlyDeliveredOS` 给"别再悄悄加回来"留了守卫。

**代价与边界**

- 想在 Linux 服务器上跑的用户没有官方路径；我们不再提供 systemd 单元或安装脚本，
  也不再接受"Linux 上怎么起不来"的缺陷报告（它会得到 `ErrUnsupportedPlatform`）；
- `GOOS=linux go build` 仍会成功——这是刻意的：**能编译不等于支持**，README/设计文档/
  安装指南都在显眼处写了这一点；
- 守卫的边界要说清：`TestPlatformSupportedOnlyDeliveredOS` 只能断言"交付平台上返回 true"，
  `ErrUnsupportedPlatform` 那条分支**没有机器执行**（Linux 已退出 CI）。它是代码审查层面的
  保证，不是实测结论——写在这里，免得日后被当成"验过"；
- 若将来恢复 Linux，恢复点清单：`datadir_linux.go`（XDG）+ `platformSupported()` 改真、
  `singleton_unix.go` 的构建标签加回 `linux`、`deploy/linux/` 单元文件、ufw 文案与
  `firewall_test.go` 用例、CI 的 ubuntu 档与 soak 判据、以及**一份真机验收记录**。
  最后一项才是真正的工作量。
