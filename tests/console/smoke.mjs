// 控制台前端冒烟测试：jsdom + 受控 fetch 桩，验证 §16 行为契约。
import { readFileSync } from "node:fs";
import { JSDOM, VirtualConsole } from "jsdom";

const DIR = new URL("../../src/web/console/", import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1");
const html = readFileSync(DIR + "/index.html", "utf8");
const appjs = readFileSync(DIR + "/app.js", "utf8");

const errors = [];
const vc = new VirtualConsole();
vc.on("jsdomError", (e) => errors.push("jsdomError: " + e.message));
vc.on("error", (...a) => errors.push("console.error: " + a.join(" ")));

const dom = new JSDOM(html, {
  url: "http://127.0.0.1:7864/console",
  runScripts: "outside-only",
  pretendToBeVisual: true,
  virtualConsole: vc,
});
const { window } = dom;

// 环境补齐
window.TextEncoder = TextEncoder;
window.TextDecoder = TextDecoder;
window.ReadableStream = ReadableStream;
// jsdom 自带 performance，无需替换
const dialogs = [];
window.HTMLDialogElement.prototype.showModal = function () { dialogs.push(this.id); this.open = true; };
window.HTMLDialogElement.prototype.close = function () { this.open = false; };
window.confirm = () => true;
window.open = () => ({ close() {}, location: { assign() {} } });

// fetch 桩
const calls = [];
// 第二次 Responses 请求故意不带 `event:` 行，验证前端按 data.type 回退。
let responsesCalls = 0;
function json(body, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}
window.fetch = async (path, init = {}) => {
  const body = init.body ? JSON.parse(init.body) : null;
  calls.push({ path, method: init.method || "GET", body });

  if (path === "http://127.0.0.1:7865/healthz") {
    return json({ status: "ok" });
  }
  if (path === "/healthz") {
    return json({
      status: "ok", database: "ok", auth_mode: "oauth", auth_status: "authorized",
      auth_user_id: "1234567890", auth_expires_at: "2026-03-01T10:00:00Z",
      auth_refresh_expires_at: "2026-03-31T10:00:00Z",
      response_retention: "168h0m0s", concurrency: { active: 1, limit: 8 },
      gateway_auth_required: false,
    });
  }
  if (path === "/console/api/settings") {
    if ((init.method || "GET") === "PUT") {
      // 19999 模拟"端口被占用"：后端保存前试绑失败会回 400。
      if (body.port === 19999) {
        return json({ error: { code: "settings_port_in_use", message: "端口 19999 现在被占用（可能已有旧实例或别的程序在用）：换一个端口，或选「自动」。" } }, 400);
      }
      // 7865 模拟桌面端热切换成功：switched=true，前端轮询新端口后跳转。
      if (body.port === 7865) {
        return json({ port_mode: body.port_mode, port: 7865, configurable: true, switched: true,
          default_port: 7864, min_port: 1024, max_port: 65535, listen_addr: "127.0.0.1:7865" });
      }
      // 回显保存结果：前端据此提示"重启生效"并刷新表单。
      return json({ port_mode: body.port_mode, port: body.port, configurable: true, restart_required: true,
        default_port: 7864, min_port: 1024, max_port: 65535, listen_addr: "127.0.0.1:7864" });
    }
    // listen_addr 是"当前运行端口"的唯一来源：自动端口模式下列表里只有它有真实端口。
    return json({ port_mode: "fixed", port: 7864, configurable: true,
      default_port: 7864, min_port: 1024, max_port: 65535, listen_addr: "127.0.0.1:7864",
      version: "v1.9.0", platform: "darwin/arm64", build_time: "2026-12-13T17:38:38Z" });
  }
  if (path === "/v1/models" || path === "/console/api/models") {
    return json({ object: "list", data: [
      { id: "deepseek-v4", display_name: "DeepSeek V4", context_window: 128000, max_input_tokens: 128000, max_output_tokens: 8192, capabilities: { tools: true, reasoning: true } },
      { id: "glm-5", display_name: "GLM 5", context_window: 200000 },
    ] });
  }
  if (path.startsWith("/console/api/responses") && (init.method || "GET") === "GET") {
    return json({ data: [
      // 未启用保留策略时后端发 Go 零值，前端必须显示 "--" 而不是 0001-01-01。
      { id: "resp_a1", model: "deepseek-v4", status: "completed", created_at: "2026-02-20T08:00:00Z", expires_at: "0001-01-01T00:00:00Z" },
      // 真实字段是 parent_response_id（不是请求体的 previous_response_id）。
      { id: "resp_b2", model: "glm-5", status: "in_progress", created_at: "2026-02-20T09:00:00Z", parent_response_id: "resp_a1" },
    ], next_cursor: null });
  }
  if (path === "/console/api/model-usage") {
    return json({ data: [{ model: "deepseek-v4", count: 12 }, { model: "glm-5", count: 3 }] });
  }
  if (path === "/console/api/request-history") {
    // 真实服务端恒为 12 个 5 分钟桶（空桶补 0）。
    const buckets = Array.from({ length: 12 }, (_, i) => ({
      bucket: new Date(Date.parse("2026-02-20T08:00:00Z") + i * 5 * 60000).toISOString(),
      count: i + 1,
    }));
    return json({ data: buckets });
  }
  if (path === "/console/api/aliases") {
    if ((init.method || "GET") === "PUT") return json({ ok: true });
    return json({ aliases: { fast: "deepseek-v4" }, supported: ["deepseek-v4", "glm-5"] });
  }
  if (path === "/console/api/models/refresh") return json({ data: [] });
  if (path === "/v1/chat/completions" || path === "/console/api/chat/completions") {
    const chunks = [
      { choices: [{ delta: { role: "assistant", reasoning_content: "先想" }, finish_reason: "" }] },
      { choices: [{ delta: { role: "assistant", content: "你好" }, finish_reason: "" }] },
      { choices: [{ delta: { content: "世界" }, finish_reason: "stop" }] },
      { choices: [], usage: { prompt_tokens: 3, completion_tokens: 4, total_tokens: 7 } },
    ];
    const enc = new TextEncoder();
    const body = new ReadableStream({
      start(c) {
        for (const ch of chunks) c.enqueue(enc.encode("data: " + JSON.stringify(ch) + "\n\n"));
        c.enqueue(enc.encode("data: [DONE]\n\n"));
        c.close();
      },
    });
    return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
  }
  if (path === "/v1/responses" || path === "/console/api/responses") {
    const enc = new TextEncoder();
    const ev = (name, obj) => enc.encode("event: " + name + "\ndata: " + JSON.stringify(Object.assign({ type: name }, obj)) + "\n\n");
    responsesCalls += 1;
    const legacy = responsesCalls > 1;
    const frames = legacy
      // 模拟反代/网关剥掉 event: 行：前端必须按 data.type 回退，否则正文永远不更新。
      ? [
        enc.encode('data: {"type":"response.created","response":{"id":"resp_legacy"}}\n\n'),
        enc.encode('data: {"type":"response.output_text.delta","delta":"兼容"}\n\n'),
        enc.encode('data: {"type":"response.completed","response":{"id":"resp_legacy","output_text":"兼容","usage":{"total_tokens":3}}}\n\n'),
      ]
      : [
        ev("response.created", { response: { id: "resp_new" } }),
        ev("response.output_item.added", { output_index: 0 }),
        ev("response.output_text.delta", { delta: "回答" }),
        ev("response.output_item.done", { output_index: 0 }),
        ev("response.completed", { response: {
          id: "resp_new", status: "completed", output_text: "回答",
          usage: { input_tokens: 2, output_tokens: 1, total_tokens: 3 }, output: [],
        } }),
      ];
    const body = new ReadableStream({
      start(c) {
        for (const f of frames) c.enqueue(f);
        c.close();
      },
    });
    return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
  }
  // 概览页的上游额度：形状对齐 GET /console/api/quota（BYPASSED = 非工作时段）。
  if (path.startsWith("/console/api/quota")) {
    return json({ available: true, quota: {
      level: "L4", status: "BYPASSED", reason: "OUTSIDE_WORK_TIME",
      five_hour: { period: "5H", status: "NOT_STARTED", used: 0, limit: 165000000,
        usage_percent: 0, warning_percent: 70 },
      seven_day: { period: "7D", status: "ACTIVE", used: 592806359, limit: 600000000,
        usage_percent: 98, warning_percent: 70, reset_at: "2026-12-15T15:38:29+08:00" },
      work_time_zone: "Asia/Shanghai", work_start: "08:30", work_end: "17:30",
      fetched_at: "2026-12-13T10:00:00Z",
    } });
  }
  if (path.startsWith("/auth/codefree/status")) return json({ completed: false });
  if (path === "/auth/codefree/start") return json({ authorization_url: "https://srdcloud.cn/oauth/authorize?x=1", state: "st1" });
  return json({ error: { message: "unexpected " + path } }, 404);
};

// 运行 app.js（readyState 已 complete → 直接 boot）
window.eval(appjs);

const $ = (s) => window.document.querySelector(s);
const txt = (s) => (($(s) && $(s).textContent) || "").trim();
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const results = [];
function check(name, cond, detail) {
  results.push({ name, ok: !!cond, detail: detail || "" });
}

await sleep(150);

// 1. 初始视图与壳
check("初始视图为概览", $("#view-overview").classList.contains("is-active"));
check("hash 被规范化为 #overview", window.location.hash === "#overview", window.location.hash);
check("导航高亮概览", $('.nav-item[data-view="overview"]').classList.contains("is-active"));

// 2. /healthz 渲染
check("health 标题", txt("#healthTitle") === "服务运行中", txt("#healthTitle"));
check("health chip", txt("#healthChip") === "正常", txt("#healthChip"));
check("数据库状态", txt("#databaseStatus") === "ok");
check("授权模式", txt("#authMode") === "oauth");
check("用户脱敏", txt("#authUser") === "1***0", txt("#authUser"));
check("并发上限", txt("#concurrencyLimit").includes("8"), txt("#concurrencyLimit"));
check("保留期", txt("#retentionValue") === "168h0m0s", txt("#retentionValue"));
check("在线指示", $("#liveIndicator").classList.contains("is-ok"));

// 3. 概览列表
check("最近请求行", $("#recentActivity").querySelectorAll(".activity-row").length === 2,
  String($("#recentActivity").querySelectorAll(".activity-row").length));
check("模型用量行", $("#modelUsage").querySelectorAll(".usage-row").length === 2);
check("并发柱状图", $("#concurrencyBars").querySelectorAll("span").length === 12,
  String($("#concurrencyBars").querySelectorAll("span").length));
check("峰值文案", txt("#concurrencyPeak").includes("峰值 12"), txt("#concurrencyPeak"));
// 额度卡片：BYPASSED 要解释成「非工作时段 · 不限额」，周窗口 98% 要落成告警色。
check("额度等级", txt("#quotaLevel") === "L4", txt("#quotaLevel"));
check("额度整体状态", txt("#quotaState") === "非工作时段 · 不限额", txt("#quotaState"));
check("额度窗口两个", $("#quotaWindows").querySelectorAll(".quota-window").length === 2);
check("5H 未开始", $("#quotaWindows").textContent.includes("尚未开始计时"), txt("#quotaWindows"));
check("7D 用量文案", $("#quotaWindows").textContent.includes("已用 98%"), txt("#quotaWindows"));
check("7D 进度条告警", $("#quotaWindows").querySelectorAll(".quota-track i.is-warn").length === 1,
  String($("#quotaWindows").querySelectorAll(".quota-track i").length));
check("额度说明含工作时时段", txt("#quotaNote").includes("08:30"), txt("#quotaNote"));

// 4. 模型目录
check("模型表行数", $("#modelRows").querySelectorAll("tr").length === 2);
check("模型 ID 复制按钮存在", Boolean($("#modelRows [data-copy-text='deepseek-v4']")));
check("模型能力标签", $("#modelRows").textContent.includes("深度思考"));
check("模型名称列用 display_name", $("#modelRows tr").querySelectorAll("td")[2].textContent === "DeepSeek V4",
  $("#modelRows tr").querySelectorAll("td")[2].textContent);
check("chat 模型下拉", $("#chatModel").querySelectorAll("option").length === 2);
// 别名在进入 models 视图时加载，见下方检查

// 5. 视图切换
$('.nav-item[data-view="models"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
check("切换到模型目录", $("#view-models").classList.contains("is-active"));
await sleep(120);
check("别名渲染", $("#aliasRows").querySelectorAll("tr").length === 1, String($("#aliasRows").querySelectorAll("tr").length));
check("切换后 hash", window.location.hash === "#models", window.location.hash);

// 6. 授权视图渲染（已授权 → 登录禁用）
$('.nav-item[data-view="auth"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
check("授权标题", txt("#authPanelTitle") === "已授权", txt("#authPanelTitle"));
check("登录按钮禁用", $("#loginButton").disabled === true);
check("退出按钮可用", $("#logoutButton").disabled === false);

// 7. 主题切换
$("#themeToggle").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
check("暗色类生效", window.document.body.classList.contains("theme-dark"));
check("html 同步暗色类", window.document.documentElement.classList.contains("theme-dark"));
check("主题 cookie 写入", window.document.cookie.includes("console-theme=dark"), window.document.cookie);

// 8. 工具页命令包含 origin
$('.nav-item[data-view="tools"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
check("curl 命令含基址", txt("#curlManual").includes("http://127.0.0.1:7864/v1/chat/completions"), txt("#curlManual").slice(0, 80));
check("codex 配置含 model", txt("#codexManual").includes('model = "deepseek-v4"'));
check("windows 安装命令", $("#windowsSetupCommand").value.includes("setup.ps1"));

// 9. Chat 流式
$('.nav-item[data-view="chat"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
$("#chatUser").value = "你好";
$("#chatForm").dispatchEvent(new window.Event("submit", { bubbles: true, cancelable: true }));
await sleep(250);
check("chat 正文聚合", txt("#chatContent") === "你好世界", JSON.stringify(txt("#chatContent")));
check("chat reasoning 仅一个别名", txt("#chatReasoning") === "先想", JSON.stringify(txt("#chatReasoning")));
check("chat usage 渲染", txt("#chatUsage").includes("total_tokens"));
check("chat 耗时", /s$/.test(txt("#chatElapsed")), txt("#chatElapsed"));
check("chat 请求体 stream", (calls.find((c) => c.path === "/console/api/chat/completions") || {}).body.stream === true);
check("chat 思考过程 Tab 有数据角标", $('#chatOutputPanel .tab[data-tab="reasoning"]').classList.contains("has-data"));
$("#chatClearOutput").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
check("chat 清空输出后正文为空", txt("#chatContent") === "", txt("#chatContent"));

// 10. Responses 流式
$('[data-debug-tab="responses"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
$("#responseInput").value = "问一句";
$("#responsesForm").dispatchEvent(new window.Event("submit", { bubbles: true, cancelable: true }));
await sleep(250);
check("responses 响应 ID", txt("#responseID") === "resp_new", txt("#responseID"));
check("responses 正文", txt("#responseContent").includes("回答"), txt("#responseContent"));
check("responses 事件计数", txt("#responseEvents").includes("#5") && txt("#responseEvents").includes("response.output_item.added"),
  txt("#responseEvents"));
check("responses usage", txt("#responseUsage").includes("total_tokens"));
check("responses 请求体 store", (calls.find((c) => c.path === "/console/api/responses") || {}).body.store === true);
// 14. 剥掉 event: 行的兼容路径（历史事故回归）
$("#responseInput").value = "再来";
$("#responsesForm").dispatchEvent(new window.Event("submit", { bubbles: true, cancelable: true }));
await sleep(250);
check("无 event 行时按 data.type 回退", txt("#responseContent").includes("兼容"), txt("#responseContent"));

// 11. 历史 + 详情弹窗 + 删除
$('.nav-item[data-view="history"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(120);
check("历史行数", $("#historyRows").querySelectorAll("tr").length === 2);
{
  const row1 = $("#historyRows").querySelectorAll("tr")[0].querySelectorAll("td");
  const row2 = $("#historyRows").querySelectorAll("tr")[1].querySelectorAll("td");
  check("零值 expires_at 显示 --", row1[5].textContent === "--", row1[5].textContent);
  check("父响应列用 parent_response_id", row2[6].textContent === "resp_a1", row2[6].textContent);
}
$("#historySearch").value = "glm";
$("#historySearch").dispatchEvent(new window.Event("input", { bubbles: true }));
check("历史筛选", $("#historyRows").querySelectorAll("tr").length === 1, String($("#historyRows").querySelectorAll("tr").length));
$("#historyRows [data-detail]").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(120);
check("详情弹窗打开", dialogs.includes("historyDialog"), JSON.stringify(dialogs));
check("详情弹窗含复制内容按钮", Boolean($("#copyResponseJSON")));

// 12. 别名保存载荷
$('.nav-item[data-view="models"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
$("#saveAliases").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(80);
const put = calls.find((c) => c.method === "PUT" && c.path === "/console/api/aliases");
check("别名 PUT 载荷", put && put.body && put.body.aliases && put.body.aliases.fast === "deepseek-v4", JSON.stringify(put && put.body));

// 15. 设置页：端口自动/手动（桌面端）
$('.nav-item[data-view="settings"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(80);
check("设置页表单可见", !$("#settingsForm").hidden && $("#settingsUnsupported").hidden);
check("设置页回显 fixed", $("#portModeFixed").checked === true);
check("设置页回显端口", $("#portValue").value === "7864", $("#portValue").value);
// 页面要回答"我现在跑在哪个端口"：自动端口模式下 location.port 推不出来，只能靠后端。
check("设置页显示当前运行端口", txt("#settingsLiveAddr") === "127.0.0.1:7864", txt("#settingsLiveAddr"));
check("侧边栏展示版本号", txt("#appVersion") === "v1.9.0", txt("#appVersion"));
$('.nav-item[data-view="about"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(80);
check("关于页展示版本", txt("#aboutVersion") === "v1.9.0", txt("#aboutVersion"));
check("关于页展示平台", txt("#aboutPlatform") === "darwin/arm64", txt("#aboutPlatform"));
check("关于页构建时间转本地格式", /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/.test(txt("#aboutBuildTime")), txt("#aboutBuildTime"));
$('.nav-item[data-view="settings"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(80);
check("运行端口条说明提示", txt("#settingsLiveHint").includes("默认 7864"), txt("#settingsLiveHint"));
$("#portModeAuto").checked = true;
$("#portModeAuto").dispatchEvent(new window.Event("change", { bubbles: true }));
check("选自动后端口框禁用", $("#portValue").disabled === true);
$("#settingsSave").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(80);
const setPut = calls.find((c) => c.method === "PUT" && c.path === "/console/api/settings");
check("设置保存 PUT 载荷 auto", setPut && setPut.body && setPut.body.port_mode === "auto", JSON.stringify(setPut && setPut.body));
check("设置保存提示重启", txt("#toast").includes("重启"), txt("#toast"));
// 保存前后端会试绑端口；占用时回 400，页面必须把后端那句人话显示出来。
$("#portModeAuto").checked = false;
$("#portModeFixed").checked = true;
$("#portValue").disabled = false;
$("#portValue").value = "19999";
$("#settingsSave").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(80);
check("端口占用时显示后端提示", txt("#toast").includes("被占用"), txt("#toast"));
// 热切换成功：保存 7865 后探测新端口并自动跳转。
let redirectedTo = "";
window.__cfNavigate = (u) => { redirectedTo = u; };
$("#portValue").value = "7865";
$("#portValue").dispatchEvent(new window.Event("input", { bubbles: true }));
check("端口预览实时更新", txt("#portPreview").includes("127.0.0.1:7865/console/"), txt("#portPreview"));
$("#settingsSave").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(620);
check("热切换提示新端口", txt("#toast").includes("7865"), txt("#toast"));
check("热切换自动跳转新地址", redirectedTo === "http://127.0.0.1:7865/console/?switched=7865#settings", redirectedTo);

// 13. 错误处理：fetch 失败不应崩溃
check("无控制台错误", errors.length === 0, errors.join(" | "));

const failed = results.filter((r) => !r.ok);
for (const r of results) console.log((r.ok ? "PASS " : "FAIL ") + r.name + (r.ok ? "" : "  <- " + r.detail));
console.log("\n" + (results.length - failed.length) + "/" + results.length + " 通过");
if (failed.length) process.exitCode = 1;
dom.window.close();
process.exit(failed.length ? 1 : 0);
