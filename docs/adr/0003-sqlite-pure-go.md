# ADR-0003：使用纯 Go SQLite 驱动（modernc.org/sqlite）

- 状态：已接受
- 日期：2026-12-09
- 关联：ADR-0002

## 背景

原版 Windows 网关使用 SQLite 存储 responses / supported_models / model_aliases / requests。Go 生态常见选择：

- `mattn/go-sqlite3`：成熟、最快，但 **必须 CGO**；
- `modernc.org/sqlite`：纯 Go 翻译版，无 CGO；
- 其他嵌入式 KV（bbolt/badger）：需重写全部查询语义。

## 决策

采用 **`modernc.org/sqlite`**（纯 Go）。

## 理由

- 形态 A 要求 `CGO_ENABLED=0` 全平台交叉编译（ADR-0002）；`mattn/go-sqlite3` 会直接破坏该约束；
- 存储层 SQL 与 `database/sql` 兼容，未来可无痛换回 `mattn`（仅改 import 与 DSN）；
- 本项目写入量小（请求留档 + 模型目录），性能非瓶颈；读多写少且启 WAL。

## 后果

- 二进制体积增加约 3–5 MB；
- 需在 `store` 层封装 DSN（`_pragma=journal_mode(WAL)`、`busy_timeout`），避免两驱动 DSN 语法差异外泄；
- TC-STO-01/02 需额外验证并发写入下的 `SQLITE_BUSY` 重试策略；
- **禁止**在 `internal/store` 之外直接 import 驱动包。
