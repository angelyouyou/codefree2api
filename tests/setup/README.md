# 安装器测试（`tests/setup/`）

验证 `docs/assets/baseline/setup.sh` / `setup.ps1`（也就是 `/setup.sh`、`/setup.ps1` 两个端点内嵌的同一份字节）在**真实 shell / 真实 PowerShell** 下的行为：备份与恢复、幂等、错误分支、网关鉴权，以及两个平台的安装器是否**语义等价**。Go 侧只负责"把脚本发出去"，脚本自身的行为只能这样测。

| 文件 | 作用 | 断言数 |
|---|---|---|
| `run.sh` | `setup.sh` 功能测试（bash） | 75 |
| `run.ps1` | `setup.ps1` 功能测试（Windows PowerShell 5.1） | 80 |
| `parity.py` | 两个脚本的等价性对拍（双胞胎 HOME） | 31 |
| `mock_gateway.py` | 只实现 `/healthz` + `/v1/models` 的可切换网关 | — |

## 为什么这么测

- **不能直接跑在开发机上**：安装器会写 `~/.codex`、`~/.codefree2api`、`~/.local/bin`、`~/.omo` 和 rc 文件，等于把开发者真实的客户端配置改掉。所以每组用例用独立 `HOME`（`mktemp -d`）。
- **不能只跑真网关**：要覆盖"要求鉴权 / 错误 key / 不可达"这些分支，改真实网关配置比启动 mock 慢得多。`mock_gateway.py` 用参数切换鉴权模式，端口由内核分配后写进 `--port-file`，避免固定端口冲突。
- **不能依赖真实客户端**：`codex` / `claude` / `omo` 用替身覆盖调用契约（`codex debug models` 输出、`omo auth check`、`omo --print`），验证的是"脚本怎么调、拿到什么就写什么"，真实客户端联动另行手工验证。
- **等价性要单独测**：`setup.sh` 与 `setup.ps1` 的**文件布局必须不同**（PowerShell 用 `.ps1` 启动器、`$env:NAME = 'v'` 的环境文件），所以对拍比较的是**语义**（TOML 字段、JSON 结构、环境变量字典、清单三列的 `existed/absent`），不是文件名和字节。

## 运行

```bash
# setup.sh 功能测试（macOS 直接跑；Windows 用 Git Bash）
bash tests/setup/run.sh
PYTHON='C:/path/to/python.exe' bash tests/setup/run.sh --keep   # 保留现场

# setup.ps1 功能测试（Windows；python 不在 PATH 时用 $env:PYTHON 指定）
powershell.exe -NoProfile -ExecutionPolicy Bypass -File tests/setup/run.ps1
powershell.exe ... -File tests/setup/run.ps1 -Keep

# 两个脚本对拍（Windows 上会自动找 bash.exe / powershell.exe）
python3 tests/setup/parity.py --keep

# 或走 make
make setup-test          # run.sh
make setup-test-ps1      # run.ps1
make setup-parity        # parity.py
```

退出码 0 = 全部断言通过。依赖：`bash`、`curl`、`python3 ≥ 3.11`（脚本自身的要求）、`powershell.exe`（仅 ps1 与对拍）。

## `run.sh` 用例分组（`setup.sh`）

| 组 | 动作 | 覆盖 | 断言数 |
|---|---|---|---|
| A | `ACTION=4`（全新 HOME） | Codex `config.toml`（根键/provider/`wire_api="responses"`/模型目录引用）、模型目录 30+ 字段（所选模型置顶、截断上限）、Claude env 全字段、启动器 `CLAUDE_BIN` 覆盖、OmO `baseUrl`/白名单/能力、rc 占位 key 一次、清单 5 条 `absent` | 31 |
| B | 同 HOME 再跑 `ACTION=4` | rc marker 不重复、provider 节不重复、清单不新增、指针不换目标 | 5 |
| C | `ACTION=1` → `ACTION=9` | 用户原有配置保留、备份副本逐字节一致、恢复后逐字节回滚（含 rc 占位 key 一并撤掉）、`absent` 文件被删、未涉及文件不动、指针清除而清单保留、无清单时报错 | 12 |
| D | 错误分支 | 未知模型 / 网关不可达 / 动作 0 / 无效动作，均给中文提示且不落半成品 | 8 |
| E | `ACTION=5` | 网关、模型列表、目录校验结果展示 | 4 |
| F | 鉴权模式（mock 要求 Bearer） | 未给 key 失败、正确 key 写入 provider 与 env、错误 key 被拒 | 8 |
| G | PATH 里没有 `codex`/`claude`/`omo` | 安装仍以 0 退出，三类配置全部写入（回归"裸 `return` 被 `set -e` 当成失败"的缺陷） | 5 |

**Windows 上 `run.sh` 会跳过 4 条权限断言**（`0600`/`0755`）：Windows 不实现 POSIX 权限位，MSYS 一律回报 644，`umask 077` + `chmod` 必须在 macOS 上复核——跳过会打印 `skip` 行，不算通过。Linux 不在交付范围（ADR-0005），不作为复核环境。

## `run.ps1` 用例分组（`setup.ps1`）

| 组 | 动作 | 覆盖 | 断言数 |
|---|---|---|---|
| A | `-Action 4`（全新 HOME） | Codex `config.toml`（含 BOM 与 `-Action` 可达性无关的语义字段）、模型目录 JSON（2 个模型、priority 1/2、`context_window`、`input_modalities` 的 `image`）、Claude env（base/token/model/上下线上限/遥测开关）、启动器 `.ps1` + `.cmd`、OmO `models.json`、`profile.ps1` 占位 key、清单 6 条 `absent`、中文提示 | 35 |
| B | 同 HOME 再跑 | profile marker 不重复、provider 节不重复、清单不新增、指针不换目标、目录不累积 | 6 |
| C | `-Action 1` → `-Action 9` | 用户 `[profiles.work]` 与根键保留、旧 `model` 被替换、备份逐字节一致、恢复后逐字节回滚（含 `profile.ps1` 占位 key）、新增文件被删、清单保留 | 14 |
| D | 错误分支 | 未知模型 / 网关不可达 / 无效动作均非 0 且有中文提示；`-Action 0` 不写文件 | 9 |
| E | `-Action 5` | 网关、鉴权状态、模型列表展示；只读动作不写配置 | 5 |
| F | 鉴权模式 | 未给 key 失败、正确 key 写入 `experimental_bearer_token` 与 `ANTHROPIC_AUTH_TOKEN`、错误 key 被拒 | 7 |
| G | 自检 | 不残留临时目录、脚本带 UTF-8 BOM、支持 `-Action`、可被 PowerShell 5.1 解析 | 4 |

## `parity.py` 对拍维度

| 组 | 维度 | 说明 | 断言数 |
|---|---|---|---|
| A | 安装 | 两边退出码 0（`HOME` 里没有 `codex`/`claude`/`omo` 也必须成功） | 2 |
| B | Codex 配置语义 | TOML 解析后比较根键、provider 表、`wire_api`、`base_url`、用户自定义表/根键是否保留 | 6 |
| C | 模型目录 | JSON 逐字段相等、条目数、置顶与 priority | 3 |
| D | OmO 配置 | `models.json` 完全相等、`baseUrl`、白名单 | 3 |
| E | Claude 环境 | `export K=V` 与 `$env:K = 'V'` 归一后比较键集合与值 | 3 |
| F | 备份清单 | 三列 TSV、共同目标（codex/omo）的 `existed/absent` 一致、备份逐字节等于安装前 | 5 |
| G | 恢复 | 两边 `ACTION=9` 后除 `backups/` 外逐字节回到安装前状态 | 6 |
| H | 失败分支 | 未知模型两边都非 0、都提示"模型不在网关目录中"、都不覆盖用户配置 | 3 |

## 这批测试发现并修复的安装器缺陷

基线脚本是"能跑就行"的手写脚本，这里如实记录测试暴露的问题（都已修在 `docs/assets/baseline/` 与 `src/internal/setup/assets/` 两份同字节副本上）：

| # | 脚本 | 缺陷 | 后果 | 覆盖用例 |
|---|---|---|---|---|
| 1 | sh | `verify_codex_catalog` 用裸 `return` 退出 | 返回值是 `command -v codex` 的 1，`set -e` 下**静默中断**：Codex 配好了，Claude Code / OmO 整段被跳过 | `run.sh` G、`parity` A1 |
| 2 | sh | 恢复时只回滚清单里的文件 | rc 文件里残留占位 `OPENAI_API_KEY`，会盖掉用户真正的 key | `run.sh` C |
| 3 | ps1 | `$entries.Add([ordered]@{ … }` 少一个 `)` | 整个脚本 **parse 失败**，`/setup.ps1` 一次都跑不起来 | `run.ps1` G4 |
| 4 | ps1 | 文件是 UTF-8 **无 BOM** | PowerShell 5.1 按 ANSI/GBK 解码：中文全乱码，并连带引号错配产生语法错误 | `run.ps1` G2 |
| 5 | ps1 | `Set-StrictMode -Version Latest` + 可选上游字段 | `PropertyNotFoundStrict` 中断，网关少返回 `capabilities.image` 就装不完 | `run.ps1` A14–A16 |
| 6 | ps1 | 文档写 `-Action 1`，脚本只读环境变量 | 按文档执行等于空跑（走交互菜单/默认动作） | `run.ps1` G3 |
| 7 | ps1 | `[Environment]::UserInteractive` 判断交互 | 重定向 stdin（自动化、`iex`、CI）时仍为 `true`，会去读标准输入 | `run.ps1` 全组（均以管道执行） |
| 8 | ps1 | `Get-Content` 读无 BOM 的 UTF-8 `config.toml` | 中文注释按 ANSI 解码，乱码字节吃掉换行 → "按行删除旧 `model`" 失效，合并出重复 `model` | `parity` B1/B5、`run.ps1` C4 |
| 9 | ps1 | `Add-Content -Encoding UTF8` | PowerShell 5.1 会写 BOM；追加到 rc 文件等于在文件中间插入 BOM | `run.ps1` A29/B2、`parity` E |

## 已知边界

| 项 | 说明 |
|---|---|
| 真实 daemon 重启 | `pkill` / `launchctl` / `schtasks` 分支在替身下不触发；真实 Codex daemon 重启未验证 |
| 真实客户端联动 | `omo auth check`、`claude` 对话、`codex debug models` 的真实输出未验证，只验证调用契约 |
| POSIX 权限位 | Windows 不模拟 `0600`/`0755`，权限断言只在 macOS 有意义（`run.sh` 在 Windows 上跳过 4 条） |
| MSYS PATH | 在 Git Bash 上 `PATH` 必须用 POSIX 形式（`/c/...`），Windows 形式（`C:/...`）会让 `command -v` 找不到替身；这只影响开发机测试，不影响 macOS 目标平台 |
| 真实网关 | 对拍用 mock；真实二进制的联调另有手工实测（见设计文档 §8.3） |
