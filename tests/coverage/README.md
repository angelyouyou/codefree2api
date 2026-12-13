# UC 覆盖登记表（`tests/coverage/`）

这里回答一个 `go test ./...` 回答不了的问题：**《设计文档》§15 的 128 条 UC，有多少条真的被测试证明过？**

| 文件 | 作用 |
|---|---|
| `uc-coverage.json` | 128 条逐条归属：类别 + 指向的测试函数/脚本 + 缺口备注 |
| `../../scripts/ops/uc-coverage.py` | 校验并执行（`--run`），生成 `docs/reports/uc-coverage.md` |

## 字段约定

```json
{
  "id": "UC-CHAT-06",
  "kind": "partial",
  "check": "go test ./internal/api -run ^TestChatStreamTruncated$",
  "runnable": true,
  "note": "本地截断分支已断言；上游真截断（finish_reason=length）需凭据"
}
```

| 字段 | 说明 |
|---|---|
| `kind` | `auto` 自动可跑 / `partial` 部分自动化 / `creds` 需真实凭据 / `os` 需目标平台真机 / `gui` 需真实界面 / `blocked` 依赖未实现功能 |
| `check` | 可执行命令。`go test` 必须带 `-run` 且正则只命中目标测试；脚本必须写成仓库相对路径 |
| `runnable` | 是否让 `--run` 真的执行它。需要外部产物（原版二进制、macOS 真机）的写 `false` |
| `note` | 缺口说明。`kind != auto` 且没有 `check` 时**必填**，否则校验器拒绝 |

## 三条硬规则（校验器强制执行）

1. **闭合**：§15 定义的用例集合与登记表必须完全相等。少一条（漏登记）、多一条（ID 拼错/已删除）都报错。
2. **引用存在**：`go test ... -run X` 里的 `X` 必须在目标包内匹配到至少一个真实测试函数；脚本路径必须存在。
   测试改名后这里立刻变红——映射不会静默失效。
3. **真跑**：`--run` 执行所有 `runnable` 的检查，`auto` 失败即非零退出；环境缺解释器（如 Windows 上没有 bash）
   标"环境跳过"，既不冒充通过也不计为失败。

## 维护姿势

- **加测试**：先在 §15 找到对应 UC，把 `kind` 从 `partial/creds/...` 改成 `auto`，`check` 指向新测试，跑一遍
  `python scripts/ops/uc-coverage.py --run --only auto`。
- **改测试名**：必须同步改这里的 `check`，否则 `make uc-coverage` 会失败——这是设计意图，不是麻烦。
- **不要为了提高"自动化率"把 `partial` 改成 `auto`**：`auto` 的含义是"这条用例的验收条件由该检查兑现"，
  主干断言不等于全兑现。宁可留着 `partial` 并在 `note` 里写清缺口。

参考读数（2026-12-10，windows/amd64）：自动可跑 82、部分自动化 25、需真凭据 4、需真机 12、需界面 2、
依赖未实现 3；可执行 100 条全部通过。
