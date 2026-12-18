# SRD Cloud 的流量计费与限额：实测与逻辑还原

> 结论先行：上游按 **token** 记账，用 **5 小时 + 7 天两个滑动窗口**卡额度，并且**只在工作日
> 08:30–17:30（Asia/Shanghai）内生效**；额度按**等级**（L1…）发放，可在额度用尽前申请升级。
> 上游不在 HTTP 响应头里下发任何配额字段，配额的唯一查询面是 `GET /api/aebackend/quota/v1/me`，
> 运行中则通过在 SSE 流里**注入配额事件帧**、或直接回 429 把"耗尽了哪个窗口"告诉客户端。
>
> 证据来源：本机 2026-12-13 的实测（真实账号、真实签名、真实云端），加上 codefree-o CLI
> （`/opt/homebrew/bin/codefree-o`）里该协议的实现。下文标注了哪些是实测、哪些是从代码读出来的。

## 1. 实测：额度查询接口

```
GET https://www.srdcloud.cn/api/aebackend/quota/v1/me
```

必带（缺任一项都是 406「认证失败,可能原因:鉴权字段未传或鉴权路由不匹配」）：

| 头 | 值 | 说明 |
| --- | --- | --- |
| `X-Cf-Token` | 本地凭据里的 `cf_token` | 和 chat 端点同一套身份 |
| `Authorization` | `Bearer <access_token>` | 这一条容易漏：chat 不需要它，额度接口需要 |
| `X-Cf-AppId` / `X-Cf-Timestamp` / `X-Cf-Nonce` / `X-Cf-Signature` | 同 chat | HMAC 签名，消息是 `GET\nappId\nTS\nNonce` |
| `userId` / `projectId` | 用户 id / `0` | 缺 `projectId` 也是 406 |
| `Clienttype` / `Clientversion` | `codefree-o` / `1.9.0` | |

本机 2026-12-13 的真实返回（账号标识已删）：

```json
{
  "level": {"level": "L4", "displayName": "L4"},
  "vip": false,
  "quotaStatus": "BYPASSED",
  "statusReason": "OUTSIDE_WORK_TIME",
  "fiveHour": {
    "status": "NOT_STARTED", "used": 0, "limit": 165000000, "usagePercent": 0,
    "warningPercent": 70, "startedAt": null, "resetAt": null
  },
  "sevenDay": {
    "status": "ACTIVE", "used": 592806359, "limit": 600000000, "usagePercent": 98,
    "warningPercent": 70,
    "startedAt": "2026-12-08T15:38:29.955+08:00",
    "resetAt":  "2026-12-15T15:38:29+08:00"
  },
  "quotaWorkTime": {"timeZone": "Asia/Shanghai", "startTime": "08:30", "endTime": "17:30"},
  "gradingPending": false,
  "canUpgrade": false,
  "nextLevel": null,
  "nextUpgradeAt": "2026-12-15T15:38:29+08:00"
}
```

从这一份数据就能读出大部分规则：

- **单位是 token**，不是请求数、不是字节。`limit`/`used` 都是 token 数（周额度 6 亿 token）。
- **周窗口是"滚动 7 天"**，不是自然周：`startedAt` 到 `resetAt` 正好 7 天，且起点是首次用量的时刻
  （15:38:29），下一次重置落在同一个钟点。
- **5 小时窗口默认未启动**：`status: NOT_STARTED`、`startedAt: null`。它从"本窗口内发送第一条消息"
  才开始计时（CLI 的工具提示原文：`从发送第一条消息开始后的5小时额度限制`），所以空闲时它一直是 0。
- **`quotaStatus: BYPASSED` + `statusReason: OUTSIDE_WORK_TIME`**：查询时刻不在工作时间内，
  额度**整体不生效**（不拦、也不计入）。这是当前能继续跑的原因——周额度已经 98%。
- **`warningPercent: 70`**：服务端下发的告警线，客户端在 70% 处开始提示，不是硬编码。
- 5 小时额度 = 165,000,000 ≈ 周额度的 27.5%，看起来是按等级按比例配的，但具体等级表在服务端，
  客户端里没有。

## 2. 状态机

`quotaStatus` / `statusReason` 是两个独立字段，组合起来决定"能不能用"：

| quotaStatus | statusReason | 含义 | 放行 |
| --- | --- | --- | --- |
| `ACTIVE` | `null` | 正常工作时段，额度生效 | 是（但受窗口余量约束） |
| `BYPASSED` | `OUTSIDE_WORK_TIME` | 非工作时间 / 非工作日 | 是，且不计入 |
| `BYPASSED` | `VIP` | VIP 不限量 | 是，且不计入 |
| `DEGRADED` | `CONFIG_UNAVAILABLE` | 额度服务自己挂了 | 客户端降级显示，不阻断 |
| `DEGRADED` | `REDIS_UNAVAILABLE` | 额度缓存（Redis）不可用，`fiveHour` / `sevenDay` 返回 `null` | 客户端降级显示，不阻断；与本地授权无关 |
| 其它 | — | 服务端拒绝 | 由 429 / 帧事件给出具体窗口 |

CLI 里的判定顺序（`zD` / `OD` 两个函数）：先看 `ACTIVE && statusReason === null` 算"正常"，
再看 `BYPASSED && OUTSIDE_WORK_TIME`，再看 `BYPASSED && VIP`。三条都不满足且 `DEGRADED` 时，
界面显示「额度系统暂时不可用」。

窗口自身还有一个 `status`：`NOT_STARTED`（5H 还没开始）/ `ACTIVE` / `EXHAUSTED`。

## 3. 请求侧：客户端要声明协议版本

chat 端点必须带这两个头，否则上游走旧协议、不返回配额信息（也就无法在流里注帧）：

```
X-Codefree-Quota-Schema: 1
codefreeClient: codefreeo
```

本项目的 `src/internal/upstream/client.go` 已经在发这两个头（`quotaSchemaValue = "1"`、
`codefreeClientValue = "codefreeo"`），但没有解析它们换来的配额事件——见第 6 节。

## 4. 正常响应里的用量

非流式 `POST /api/acbackend/codechat/v1/completions`：

```json
{"usage":{"prompt_tokens":34,"completion_tokens":3,"total_tokens":37,
          "prompt_tokens_details":{"audio_tokens":0,"cached_tokens":0}}}
```

流式（实测 41 帧）最后一帧 `choices` 为空、只带 `usage`：

```json
{"id":"chatcmpl-...","choices":[],"usage":{"prompt_tokens":37,"completion_tokens":176,
 "total_tokens":213,"prompt_tokens_details":{"audio_tokens":0,"cached_tokens":0}}}
```

要点：

- **响应头里没有任何配额信息**（实测：无 `X-RateLimit-*`、无 `X-Quota-*`、无 `Retry-After`），
  所以想只从响应头推算余量是做不到的。
- `cached_tokens` 单独计数，说明命中缓存的部分可能按不同单价折算（服务端计费，客户端拿不到价格）。
- 计费口径就是这个 `usage`：上游把 `prompt_tokens + completion_tokens` 累加进 `used`。

## 5. 额度耗尽时怎么告知

两条路径，CLI 都实现了（`m2` / `v2` / `g2` 三个函数，属于 fetch 包装层）：

**（a）HTTP 429**：响应体是 JSON，被解析成"耗尽的窗口集合"。解析失败就只当普通 429 重试。

**（b）SSE 流内注入配额帧**：上游在流里插一条 `data:` 帧（不是 `choices` 帧），字段：

```json
{"period":"5H" | "7D", "eventId":"...", "usagePercent":92, "resetAt":"...",
 "used":123, "limit":456, "exhausted":true, "canUpgrade":true}
```

CLI 的处理：逐帧扫 `data:`，凡是能解析出 `period/eventId/usagePercent` 的帧就当作配额事件；
`usagePercent >= warningPercent` 时弹提示（同一 `period:eventId:usagePercent` 只提示一次，
用 Set 去重）；若某帧标记 `exhausted`，立即 `cancel` 掉上游流并抛：

```js
{ code: "AI_QUOTA_EXHAUSTED", periods: [...], periodDetails: [{period, usagePercent, resetAt, used, limit}],
  canUpgrade: true|false, exhaustedMask?: ... }
```

也就是说：**额度耗尽是在流中途发生的，客户端必须能中断 SSE 并把结构化错误交给界面**。
CLI 还会把"耗尽窗口"记进本地 KV（键 `token_quota_exhausted_windows_v1`，60 s 粒度），
避免重启后重复弹窗。

## 6. 升级

```
POST /api/aebackend/quota/v1/me/upgrade
```

| 状态 | 含义 |
| --- | --- |
| `200` + body | 立即生效（`APPLIED`） |
| `202` | 受理但待同步（`PENDING_SYNC`），CLI 会轮询 `getMyQuota` 最多 5 次、每次间隔 500 ms |
| `409` | 不可升级 / 冲突；`body.reason` 给细分原因（见下） |
| `503` | 额度服务不可用 |

`canUpgrade` / `nextLevel` / `nextUpgradeAt` 由服务端给；`gradingPending` 表示等级评定中。

### 6.1 实测（2026-12-17，真实账号、`canUpgrade=false`）

请求与额度查询**完全同构**，只是方法换成 `POST`：

- **无请求体**（CLI 只发 `Content-Type: application/json`，不写 body）；
- 头同 §1：HMAC 签名（消息 `POST\nappId\nTS\nNonce`）+ `X-Cf-Token` + `Authorization: Bearer` +
  `userId` / `projectId`，不带 chat 专属头；
- 本机 `L5 / canUpgrade=false / nextUpgradeAt=null` 下发出去，上游回 **HTTP 409**：

```json
{"code":"AI_QUOTA_UPGRADE_NOT_AVAILABLE","message":"当前不满足升级条件",
 "reason":"LEVEL_NOT_USER_UPGRADABLE","requestId":"quota-1797484030982-1453570"}
```

结论：错误体统一是 `{code, message, reason, requestId}`；**409 不等于"同日已升"**，`reason`
才是细分原因——`LEVEL_NOT_USER_UPGRADABLE` 表示当前等级/账号不开放用户自助升级，其它
reason（如同日已升、评定中等）待能否升级时再抓。`200/202` 两条成功路径本机因不可升级仍未实测。

## 7. 对本项目的含义

现状（`src/internal/upstream/client.go`）：

- 只把 429 分类成 `RateLimitError` 并把 `Retry-After` 透传给下游，**不解析额度语义**；
- 不请求 `quota/v1/me`，控制台的"用量"页（`/console/api/model-usage`）读的是**本网关自己的**
  请求记录表（`requests.prompt_tokens/completion_tokens`），与上游额度无关；
- 因此用户看到"还有余量"但上游已经 98% 时，网关不会提前预警。

可以补的三层（按性价比排序）：

1. ~~**只读额度面板**（最小改动）~~ **已落地（2026-12-14）**：`internal/upstream/quota.go`
   + `GET /console/api/quota`（20 秒缓存、`?force=1` 穿透），概览页「上游额度」卡片显示
   等级 / 5H / 7D / 生效时段 / 是否 BYPASSED / 重置时刻。`scripts/tools/quota.py` 仍是同一
   调用的命令行版，便于脱离网关直接核对上游数字。
2. **耗尽语义化**：把上游 429 body 解析成 `UpstreamError{Code:"quota_exhausted", Periods:[...]}`，
   下游回 429 时带上"哪个窗口、何时重置"，比现在的 `Retry-After: 1` 有用得多
   （现在回 1 秒，用户一秒钟后重试还是失败）。
3. **流内配额帧透传**：`internal/api/sse.go` 目前只认 `choices` 帧；遇到配额帧会当未知帧丢弃。
   可以在丢弃前抓出来，换算成下游的 SSE `event: quota`（Anthropic 侧没有对应事件，可放
   `message_delta` 的扩展字段），或至少记日志。

不建议做的：自己算额度。`used` 是服务端累计值，客户端只知道自己发了多少 token，
不知道缓存折扣、不知道别的客户端（CLI/IDE）的消耗，本地推算必然漂移。

## 8. 未验证 / 待确认

- 等级表（L1…Ln 各自的 5H / 7D 额度）只在服务端，未取得。本机账号是 L4：
  5H = 1.65 亿、7D = 6 亿。
- 缓存 token 的计价折扣未知（只确认 `cached_tokens` 单独上报）。
- "法定节假日重置周期顺延相应天数"（CLI 的周额度提示原文）未实测——需要跨节假日观察
  `resetAt` 是否变化。
- 429 body 的具体 schema 未实测到（本机当前处于 `BYPASSED`，无法构造真实耗尽）。
  代码里能确认的只有字段名（periods / periodDetails / exhaustedMask / canUpgrade）。
- 5 小时窗口的"第一条消息"是否包含被拒的请求、是否跨请求累积，未实测。

## 附：复现

```bash
# 推荐：在仓库根或数据目录创建 .env（参考 .env.example）
python3 scripts/tools/quota.py            # 人类可读
python3 scripts/tools/quota.py --json     # 原始 JSON
```

脚本读 `~/Library/Application Support/codefree2api/codefree-auth.json`（可用 `--auth` 指定），
从 `.env` 或环境变量读取签名密钥现算签名，只发一个 GET，不改任何状态。脚本不内置默认密钥；
两处都没有 `CODEFREE_SIGNING_SECRET` 时会直接报错退出。
