# 与原版逐字段对拍（tests/diff）

上一节 `tests/setup` 验证的是"安装器能不能把网关装好"，这里验证的是**网关本身**：
同一份请求打给原版和重写版，逐字段比较入站契约。TC 编号见《设计与实现文档》§15.12
（`TC-DIFF-01`～`TC-DIFF-05`），实测矩阵见 §18。

## 什么时候用

- 改动入站契约（路由、状态码、错误码、`Content-Type`、控制台 JSON 形状）之后；
- 升级上游模型目录、调整内置兜底目录之后；
- 有人报"客户端报错信息变了"，需要判断是文案差异还是契约差异。

它不替代单测：单测证明"我们按契约实现"，对拍证明"契约和原版一致"。

## 跑起来

```bash
# 1) 先构建重写版
make build

# 2) 对拍（--ref 指向原版可执行文件）
python3 tests/diff/run.py --ref /path/to/codefree2api-server.exe

# Windows + PowerShell
py tests/diff/run.py --ref C:\path\to\codefree2api-server.exe
```

退出码 0 表示"没有非预期差异"；非零表示出现差异漂移，输出里会写明哪个用例、
哪个字段、原版是什么、我们是什么。

常用开关：

| 开关 | 作用 |
| --- | --- |
| `--ours` | 重写版可执行文件路径，默认 `dist/bin/windows-amd64/codefree2api-server.exe` |
| `--keep` | 保留临时目录（两边原始 JSON + 原版日志），排查时用 |
| `--ref-model` / `--ours-model` | 显式指定 `{model}` 占位符取值，跳过自动探测 |
| `--expected` | 换一份白名单（例如对照旧版原版做回归） |

## 它做了什么

1. 起原版：`--listen-addr 127.0.0.1:<空闲端口> --auth-file <临时>/auth.json --sqlite-path <临时>/cf.db`，
   `LOG_FILE` 指到临时目录。**auth-file 一定是全新的**：带着真实登录态去跑会拿真 token
   打上游，结果不可复现，还有泄露风险。
2. 起重写版：`-listen-addr ... -data-dir <临时>`。
3. 两边各跑一遍 `probe.py` 的 32 个用例（同一份请求体，`{model}` 各自替换成本方 canonical ID）。
4. `compare.py` 按 `expected.json` 逐用例比较，最后打印汇总表。

## 比较规则

- **比**：状态码、媒体类型（只到分号前）、响应体类别（JSON / HTML / 文本）、JSON 结构签名
  （所有键的路径）、`fields` 里点名的取值。
- **不比**：`message` 文案（中文本地化是有意差异）、数组元素个数（目录/留档数据不同）、
  `charset`（我们显式声明 `charset=utf-8`）。
- `same` 用例必须完全一致；`diverged` 用例的状态码写死在白名单里，原版或我们的行为一旦
  变了就报"漂移"——白名单是记录，不是免死金牌。

## 已登记的差异（`expected.json`）

| 用例 | 原版 | 我们 | 理由 |
| --- | --- | --- | --- |
| `healthz` | 503 + `auth_status=missing` | 200 + `auth_status=missing` | 就绪语义分层：进程可用 ≠ 上游已授权 |
| `models` / `models_query` | 503 | 200 | 目录不可用时用内置兜底，客户端启动探测不被上游拖垮 |
| `setup_sh_foreign_host` | 200（把外来 Host 写进 `DEFAULT_ORIGIN`） | 403 | 修掉原版的 DNS rebinding 洞 |

其余差异（中文文案、`auth_mode=auto`、别名预置为空、`next_cursor` 用不透明串、
控制台多两个端点）属于"实现选择"，在 §18.3 里逐条列明，不进入比较。

## 新增用例

在 `probe.py` 的 `CASES` 里加一条 `(名字, 方法, 路径, 请求体[, 额外头])`，
然后在 `expected.json` 里登记：`{}` 表示要求完全一致，`{"fields": [...]}` 表示只比这些字段。
先跑一次看两边的真实返回，再决定是"要求一致"还是"登记为差异"——

> 判据：差异是否改变了客户端的**行为**。只改提示文案 → 要求一致（比码不比文案）；
> 改了客户端要不要重试、要不要换模型、要不要弹登录 → 要么改代码对齐，要么进白名单。

## 已知边界

- 只用未登录状态跑：真实上游成功响应（200/流式）需要真凭据，属于 §18.4 的人工黑盒项
  （`TC-DIFF-01/02/03`）。
- 只覆盖单机回环：`--listen-addr` 绑定、反代场景下的 `X-Forwarded-*` 未覆盖。
- 原版是 GUI 子系统程序，从无控制台的会话直接起也能跑；若你的环境里它弹了窗口，
  用 `--keep` 看 `LOG_FILE` 日志确认它到底起没起来。
