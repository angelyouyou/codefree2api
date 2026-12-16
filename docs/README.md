# CodeFree2API 文档体系

> 本文是 `docs/` 的入口与总纲：说明文档怎么分层、每份文档的唯一职责、不同角色按什么顺序读、
> 以及修改文档时必须遵守的体例。面向使用者请先看根目录 [README](../README.md)。
>
> 文档版本：v1.8（2026-12-16，发布构建注入全局签名密钥：同步设计文档 v2.23、RTM v1.55）

## 1. 分层模型

文档按"回答什么问题"分六层，上层是下层的依据，下层不许与上层矛盾：

| 层 | 回答的问题 | 文档 | 主要读者 |
| --- | --- | --- | --- |
| L0 总纲 | 文档之间是什么关系、该读哪份 | 本文 | 所有人 |
| L1 事实与需求 | 上游长什么样、要做什么、做到哪了、怎么验收 | [逆向分析报告](analysis/reverse-engineering-report.md)、[需求追踪矩阵](requirements/rtm-ir-sr-ar.md) | 评审、开发 |
| L2 设计 | 为什么这样设计、协议与模块怎么划分 | [设计与实现文档](design/design-and-implementation.md)、[ADR](adr/) | 开发 |
| L3 实现规范 | 代码放哪、写成什么样、门禁怎么判 | [工程目录规划](design/workspace-layout.md)、[代码质量](design/code-quality.md)、[注释审计](design/code-comment-audit.md) | 开发 |
| L4 使用指南 | 怎么装、怎么接客户端、怎么排障 | [安装部署与使用指南](guides/install-and-deploy.md) | 使用者、运维 |
| L5 记录与证据 | 最近一次实测是什么结果、历史审计查过什么 | [生成报告](reports/)、[文档审计](design/document-audit.md)、[深度代码审计](design/deep-code-audit-2026-12-15.md)、[剩余工作规划](design/remaining-work-plan.md)、各文档附录 | 所有人 |

约定：**L5 不是规范**。`document-audit.md`、`deep-code-audit-2026-12-15.md`、
`remaining-work-plan.md` 是带时效的历史快照，`reports/` 是脚本生成的最近一次结果——
它们都不能当作"当前要求"引用。

## 2. 文档清单（唯一职责）

每份文档只回答一类问题，不在两份文档里重复同一份内容；重复即视为缺陷。

| 文档 | 层 | 唯一职责 | 什么时候更新 |
| --- | --- | --- | --- |
| 根 [README](../README.md) | L0 | 面向使用者的门面：是什么、装哪个、怎么跑、怎么构建 | 产品形态或入口变化 |
| 本文 | L0 | 文档分层、清单、阅读路径、编写规范 | 增删文档、调整分层 |
| [逆向分析报告](analysis/reverse-engineering-report.md) | L1 | 上游客户端的架构、协议、符号（历史快照，不改写） | 不做修订，仅追加勘误 |
| [上游计费与限额](analysis/upstream-quota-billing.md) | L1 | 上游按 token 记账的双窗口额度、状态机、耗尽协议（实测 + 代码还原） | 上游接口或规则变化时更新 |
| [需求追踪矩阵](requirements/rtm-ir-sr-ar.md) | L1 | IR→SR→AR→TC 的编号、状态、任务跟踪、逐轮变更 | 需求状态变化、验收结论变化 |
| [设计与实现文档](design/design-and-implementation.md) | L2 | 协议、转换、控制台、桌面、存储、构建、测试用例定义 | 设计决策变化 |
| [OpenAPI DTO SSOT 方案与实施记录](design/openapi-dto-ssot.md) | L2 | 以 handler DTO 为契约源、schema 生成、契约测试与实施证据 | 契约方案或实施阶段变化 |
| [ADR](adr/) | L2 | 已定型的架构决策与取舍（只增不改，废止在头部标注） | 出现新的不可逆决策 |
| [工程目录规划](design/workspace-layout.md) | L3 | 目录树、准入规则、dist 四个制品目录、布局守卫判据 | 目录结构或门禁规则变化 |
| [代码质量](design/code-quality.md) | L3 | 圈复杂度/NBNC 口径、扫描工具、豁免与坏味道清单 | 阈值或工具变化 |
| [注释审计](design/code-comment-audit.md) | L3 | 文件头/导出符号/测试函数注释的规范与逐批记录 | 注释规则变化、新批次 |
| [安装部署与使用指南](guides/install-and-deploy.md) | L4 | 交付物清单、安装、授权、接入、自启、升级、排障 | 制品命名或安装流程变化 |
| [文档审计](design/document-audit.md) | L5 | 历次文档审计的结论与遗留缺口（历史快照） | 仅追加新审计轮次 |
| [深度代码审计（2026-12-15）](design/deep-code-audit-2026-12-15.md) | L5 | 2026-12-15 深度代码审计的结论、整改提交与保留项（历史快照） | 仅追加后续校正 |
| [剩余工作规划](design/remaining-work-plan.md) | L5 | 某时点的欠账与优先级（历史快照） | 仅追加新快照 |
| [生成报告](reports/) | L5 | `ci` / `build-matrix` / `coverage` / `platform-parity` 的机器结果 | 由脚本重生成，禁止手改 |

## 3. 阅读路径

按角色走，不必从头读全部：

| 场景 | 顺序 |
| --- | --- |
| 第一次接触（约 30 分钟） | 根 [README](../README.md) → 本文 §1 → [设计文档](design/design-and-implementation.md) §1/§2 → [安装指南](guides/install-and-deploy.md) §2 |
| 要改代码 | [设计文档](design/design-and-implementation.md) 对应章 → [工程目录规划](design/workspace-layout.md) §2 → [代码质量](design/code-quality.md) → [注释审计](design/code-comment-audit.md) |
| 要发版 | [安装指南](guides/install-and-deploy.md) §1 → [设计文档](design/design-and-implementation.md) §11 → [构建矩阵报告](reports/build-matrix.md) |
| 用户报障 | [安装指南](guides/install-and-deploy.md) §8 → [设计文档](design/design-and-implementation.md) §10/§18 |
| 想知道"做到哪了" | [需求追踪矩阵](requirements/rtm-ir-sr-ar.md) §5 状态列 + [附录 B](requirements/rtm-ir-sr-ar.md#附录-b修订记录) |
| 想推翻某个结构决定 | [ADR](adr/) 先看有没有已定型结论，再回本文 §1 找对应设计章 |

## 4. 文档间关系

```
analysis（上游事实）
   │ 提供协议与符号依据
   ▼
rtm（IR→SR→AR→TC，状态唯一来源）── §15 的 TC 定义 ──▶ design（L2 设计与实现）
   ▲                                                     │
   │ 验收结论回写                                         ├──▶ workspace-layout（目录约束）
   │                                                     ├──▶ code-quality / code-comment-audit（可执行规范）
   └──────────────── reports（实测证据，脚本生成）◀──────┤
                                                         └──▶ install（面向使用者的展开）
adr（决策记录）解释 design 的"为什么"，不改设计正文
```

读图规则：**箭头只表示"依据/派生"方向**。状态与验收口径以 RTM 为准；路径以 workspace-layout 为准；
协议细节以 design 为准；三者冲突时按此优先级排错，并回写到权威文档。

## 5. 编写规范

### 5.1 编号与标题

- 一级标题 `## N. 标题`，N 从 1 连续，不跳号；二级 `### N.M 标题`；
- 附录统一写 `## 附录 X：标题`，X 用大写字母；
- 标题一旦发布不改名（外部锚点会失效），只改内容。

### 5.2 附录约定

| 附录 | 含义 |
| --- | --- |
| 附录 A | 修订记录（本文档的版本变化表） |
| 附录 B | 术语表（仅设计文档与根 README 提供，其它文档引用而不复制） |
| 附录 C | 相关文档 / 文档地图（本文档的上下游） |

例外：RTM 的附录 A 是"编号总表"、附录 B 是"修订记录"（早期结构，保持稳定不迁移，避免外部链接失效）。

### 5.3 交叉引用

- 同文档引用写 `§N.M`；跨文档用相对链接 + 锚点，如 `[§15](design/design-and-implementation.md#15-测试用例)`；
- 不复制另一份文档的正文段落，只写"见 X 文档 §Y"；
- 引用生成物时写明"以脚本最近一次输出为准"。

### 5.4 版本与修订记录

- 每份文档头部写 `文档版本`；任何内容改动都要在同轮追加一条修订记录（design 附录 A / RTM 附录 B /
  install 附录 A / workspace-layout §11 / 本文附录 A）；
- 版本双轨：设计文档 `v2.x`（结构/设计轮）、RTM `v1.x`（项目轮）；其它文档小版本自增；
- 修订记录只写"改了什么、证据在哪、什么没验"，不写过程流水账。

### 5.5 生成物与快照

- `docs/reports/` 由脚本生成，**禁止手改**；发现内容错误应改生成脚本；
- 历史快照（`document-audit.md`、`remaining-work-plan.md`、`analysis/`）只追加、不改写，并保留时效声明。

## 6. 维护规则

1. **谁改谁记**：改文档必须同轮加修订记录；跨文档改动要在两边的记录里互相指向。
2. **单一权威**：同一事实只在一份文档定义，其它文档链接过去。发现两处重复，删一处。
3. **新增文档**：先加进本文 §2 清单，再写正文；正文头部必须带"体系定位"行。
4. **删除文档**：删除后全仓搜索引用（`grep -rn 文件名`）并清理，再更新本文 §2。
5. **优先级**：RTM 状态列 > design 正文 > 其它文档；历史快照与生成物不参与仲裁。
6. **自检**：提交前跑本文附录 B 的命令，确认链接、编号、编码与追溯都成立。

## 附录 A：修订记录

| 版本 | 日期 | 变化 |
| --- | --- | --- |
| v1.0 | 2026-12-13 | 首版：六层模型、文档清单、六条阅读路径、依赖图、编号/附录/引用/版本规范、维护规则与自检命令 |
| v1.1 | 2026-12-13 | 修正交叉引用示例锚点：设计文档 §15 的实际标题是「测试用例」，锚点改为 `#15-测试用例` |
| v1.2 | 2026-12-14 | 同步 React 19 + Ant Design 6 前端架构、OpenAPI 3.0.3 / Orval 契约链路（`cmd/openapi`、`make gen-api`）以及前后端 90% 覆盖率/魔鬼数字/注释门禁说明 |
| v1.3 | 2026-12-15 | 新增《OpenAPI DTO SSOT 方案与实施计划》条目；明确契约范围为 Console/Auth API |
| v1.4 | 2026-12-15 | OpenAPI DTO SSOT 阶段 1–4 实施完成；文档更名为“方案与实施记录”，补 CI 契约门禁 |
| v1.7 | 2026-12-16 | 只允许回环监听：设计文档 v2.22 / RTM v1.54 对齐；移除 `-print-firewall-command`、防火墙告警与 `check-firewall.py` 相关口径；门禁 43 步 / 35 通过 / 8 跳过 |
| v1.8 | 2026-12-16 | 发布构建注入全局签名密钥：设计文档 v2.23 / RTM v1.55 对齐；源码不落明文，CI Secret 经 `-ldflags -X` 注入安装包 |
| v1.5 | 2026-12-15 | 文档清理：设计文档 v2.7 → v2.18、RTM v1.36 → v1.46、OpenAPI 文档 v1.0 → v1.3 的版本头对齐；CI 口径校准为 44 步 / 35 通过 / 9 跳过，覆盖率快照对齐 86/29/4/7/2；修掉 `file:///` 与 `adr/` 失效链接；`tests/console` 标记为已废弃，现行前端测试指向 `src/web/console-src`；`make ci` 自动刷新 CI 报告 |
| v1.6 | 2026-12-15 | 二轮清理：补收录《深度代码审计（2026-12-15）》并标注历史快照；校准代码质量当前值（2381 个函数 / 0.60% 重复）与注释审计的口径提示；修正 `platform-parity.md` 对拍脚本旧路径；给剩余工作规划版本头补上 v1.30–v1.33 补记说明 |
| v1.7 | 2026-12-16 | 同步产品元数据 SSOT 文档：README、安装指南、目录规划与设计文档补充 `packaging/product.json` / `make sync-product` 及 Inno/WiX 派生文件说明 |

## 附录 B：文档自检命令

提交文档改动前逐条跑，任一失败先修再提交：

| 检查 | 命令 | 通过标准 |
| --- | --- | --- |
| 需求追溯闭合 | `python3 scripts/gates/check-traceability.py` | 输出"TC 双向闭合、编号零填充、章节号连续" |
| 目录与命名 | `python3 scripts/gates/check-layout.py` | 输出"布局守卫通过"且 0 处旧字样 |
| 编码与换行 | `bash scripts/gates/check-encoding.sh` | 输出"编码守卫通过" |
| 文档内链 | `grep -rhoE '\]\([^)#]+' docs README.md \| sort -u` 后逐一确认文件存在 | 无指向不存在文件的链接 |
| 修订记录 | 人工看目标文档附录 | 本轮改动有对应条目，且写了未验边界 |
