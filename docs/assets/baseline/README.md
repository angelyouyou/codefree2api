# 安装器脚本基线（`docs/assets/baseline/`）

`setup.sh` 与 `setup.ps1` 是**给宿主 shell 执行的安装器**，不是 Go 代码：它们要调用 `launchctl` / `schtasks` / 重启客户端守护进程 / 改用户的 rc 文件，这些动作没法在网关进程里安全地重做一遍。所以两个脚本以文件形式维护，二进制通过 `go:embed` 打包，由 `GET /setup.sh`、`GET /setup.ps1` 原样下发。

## 目录角色

| 路径 | 角色 |
|---|---|
| `docs/assets/baseline/*` | **唯一可编辑的源文件**（人工维护、审查、留档） |
| `src/internal/setup/assets/*` | `go:embed` 读取的副本，**必须与 baseline 逐字节相同** |

两份文件不允许各改各的：`internal/setup` 的 `TestAssetsMatchBaseline` 做字节相等断言，`go test ./...` 一旦不一致就红。改脚本的正确姿势是"先改 baseline，再同步过去"，不是反过来。

## 来源

- 2026-12-09 从参考实现（`codefree2api-windows-amd64`，Go 网关 + 内嵌 Web 控制台）的 `/setup.sh`、`/setup.ps1` 端点抓取，作为本项目的基线；随后按本项目的端点、默认端口（`7864`）和目录约定做了移植与修补。
- 原脚本是"能跑就行"的手写脚本，缺测试；放进本仓库后由 `tests/setup/` 三套测试（`run.sh` / `run.ps1` / `parity.py`）覆盖，逐条修掉了发现的缺陷（见下表）。
- 原实现里脚本与二进制强耦合的部分（写死的上游域名、端口、客户端路径）在本项目中收敛为**一个参数**：`DEFAULT_ORIGIN` / `$defaultOrigin`，其余全部从网关 `/healthz`、`/v1/models` 现取。

## 修补记录

### 2026-12-10（`setup.sh`）

| # | 修补 | 原因 |
|---|---|---|
| 1 | 指针文件替代 `ln -sfn` | Windows 上 `ln -s` 被模拟成复制，复制一份空清单等于把指针弄丢 |
| 2 | 三处内嵌 Python 用 `harden(fd)` 取代 `os.fchmod` | Windows 的 CPython 没有 `os.fchmod`（Unix-only），`WinError 32` 直接中断 |
| 3 | `finally` 里吞掉 `OSError` | 同上：清理临时文件失败不该盖掉真正的安装结果 |
| 4 | `verify_codex_catalog` 的 `return` → `return 0` | 裸 `return` 返回 `command -v codex` 的 1，`set -e` 下静默中断，Claude Code / OmO 配置整段被跳过 |
| 5 | 恢复时新增 `remove_omo_env_key` | 原先只回滚清单里的文件，rc 里残留占位 `OPENAI_API_KEY`，会盖掉用户真正的 key |

### 2026-12-10（`setup.ps1`）

| # | 修补 | 原因 |
|---|---|---|
| 1 | 补上 `$entries.Add([ordered]@{ … })` 缺失的 `)` | 整个脚本 parse 失败，一次都跑不起来 |
| 2 | 存为 **UTF-8 with BOM** | PowerShell 5.1 对无 BOM 文件按 ANSI/GBK 解码：中文乱码并连带引号错配产生语法错误 |
| 3 | 新增 `param([string]$Action)` | 文档一直写 `-Action 1`，但脚本只读 `CODEFREE2API_ACTION`，按文档执行等于空跑 |
| 4 | 新增 `Test-Interactive`（`[Console]::IsInputRedirected`） | `[Environment]::UserInteractive` 在重定向 stdin 时仍为 `true`，自动化场景会去读标准输入 |
| 5 | 新增 `Get-PropertyValue` 并替换所有可选字段读取 | `Set-StrictMode -Version Latest` 下，网关少返回 `capabilities.image` 之类就抛 `PropertyNotFoundStrict` |
| 6 | 新增 `Read-TextFile`，统一按 UTF-8 读文件 | `Get-Content` 默认按 ANSI 解码无 BOM 的 UTF-8，用户 `config.toml` 里的中文注释会乱码，乱码字节还会吃掉换行，导致"删旧 `model`"失效 |
| 7 | 新增 `Append-Text`（`UTF8Encoding($false)`） | `Add-Content -Encoding UTF8` 在 PowerShell 5.1 会写 BOM；追加到 rc 文件等于在文件中间插入 BOM |
| 8 | 支持 `CODEFREE2API_PROFILE` 覆盖 | `$PROFILE` 在 5.1 与 pwsh 落点不同，且测试需要隔离真实 profile |
| 9 | 恢复时新增 `Remove-OmoEnvKey` | 同 `setup.sh` 第 5 条 |

## 不变量（测试保证）

- `setup.sh` 面向 POSIX（macOS/Linux）；Windows 走 `setup.ps1`，两者**文件布局故意不同**（`.ps1` 启动器、`.cmd` 包装器、`$env:NAME` 环境文件），但配置语义等价——由 `tests/setup/parity.py` 断言。
- 只有默认网关地址可参数化；脚本里不出现上游域名、`subService`、签名密钥等敏感常量。
- 脚本从不打印密钥；`claude-code.env`（`.ps1`）落盘时收紧到 `0600`（POSIX）/ 用户私有（Windows）。
- 恢复（`ACTION=9` / `-Action 9`）必须能逐字节回到安装前状态（除 `backups/` 留档外），含 rc 文件里的占位 key。
