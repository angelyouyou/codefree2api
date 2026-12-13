// 控制台「登录/退出」链路冒烟：jsdom + 受控 fetch 桩，验证前端与后端契约一致。
//
// 覆盖 §16 的授权交互契约：
//   1) 未授权时登录按钮可点、退出按钮禁用；
//   2) 点登录 → POST /auth/codefree/start 被调用，弹窗被导航到 authorization_url；
//   3) 之后每 2s 轮询 GET /auth/codefree/status?state=…，completed=true 时停止并刷新健康状态；
//   4) 点退出 → POST /auth/codefree/logout，随后健康状态回到未授权；
//   5) 轮询上限 180 次（这里用"轮询间隔确实是 2s"的弱验证替代 6 分钟真等）。
import { readFileSync } from "node:fs";
import { JSDOM, VirtualConsole } from "jsdom";

// 路径一律相对本脚本解析：写成绝对路径会让 CI（Linux/macOS runner）直接 ENOENT。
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
window.TextEncoder = TextEncoder;
window.TextDecoder = TextDecoder;
window.ReadableStream = ReadableStream;

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok: !!ok, detail: detail === undefined ? "" : String(detail) });
}

const calls = [];
const opened = [];
let authorized = false;      // 健康状态里的授权位，随登录/退出翻转
// 首屏刻意用 "expired"：真实快照在 token 过期后仍带 auth_user_id，
// 旧前端用 `|| !!auth_user_id` 兜底会把它判成"已授权"，登录按钮被禁用、无法重新登录。
let authStatusOverride = "expired";
let statusPolls = 0;
let statusCompleted = false; // 轮询何时返回 completed
const pasteRequests = []; // 粘贴完成路径收到的请求体

function json(body, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

window.fetch = async (path, init = {}) => {
  const method = (init.method || "GET").toUpperCase();
  calls.push({ path: String(path), method });

  if (path === "/healthz") {
    return json({
      status: "ok", database: "ok", auth_mode: "auto",
      // 用网关真实对外状态字（§18.3）：未登录是 "missing"，不是内部的 "unauthenticated"。
      auth_status: authStatusOverride || (authorized ? "authorized" : "missing"),
      auth_user_id: (authorized || authStatusOverride === "expired") ? "abcdef123456" : "",
      auth_expires_at: authorized ? "2026-12-09T17:00:00Z" : "",
      auth_refresh_expires_at: authorized ? "2027-01-08T17:00:00Z" : "",
      response_retention: "168h", concurrency: { active: 0, limit: 8 },
      gateway_auth_required: false,
    });
  }
  if (path === "/v1/models" || path === "/console/api/models") {
    return json({ object: "list", data: [{ id: "deepseek-v4", name: "DeepSeek V4", context_length: 128000 }] });
  }
  if (path.startsWith("/console/api/")) return json({ data: [] });
  if (path === "/auth/codefree/start" && method === "POST") {
    return json({
      authorization_url: "https://www.srdcloud.cn/login/oauth/authorize?state=st-42",
      state: "st-42",
      callback_url: "http://127.0.0.1:7864/oauth2callback?from=codefree-o&randomCode=ab12",
    });
  }
  if (path.startsWith("/auth/codefree/status")) {
    statusPolls++;
    if (statusCompleted) authStatusOverride = "";
    return json({ completed: statusCompleted });
  }
  if (path === "/auth/codefree/complete" && method === "POST") {
    // 粘贴完成路径：校验前端是否带上了 state 与粘贴原文。
    const body = JSON.parse(init.body || "{}");
    pasteRequests.push(body);
    if (String(body.input || "").includes("bad-code")) {
      return json({ error: { code: "auth_complete_failed", message: "没有找到授权码" } }, 400);
    }
    authorized = true;
    authStatusOverride = "";
    return json({ completed: true });
  }
  if (path === "/auth/codefree/logout" && method === "POST") {
    authorized = false;
    authStatusOverride = "missing";
    return json({ status: "ok" });
  }
  return json({ error: "not found" }, 404);
};

// 记录 window.open 的 URL 与随后的 location.assign（前端先开命名窗口再导航，§16.3）。
const navigations = [];
window.open = (url) => {
  opened.push(String(url));
  return {
    close() {},
    closed: false,
    location: { assign(u) { navigations.push(String(u)); } },
  };
};
window.confirm = () => true;

const $ = (sel) => window.document.querySelector(sel);
const txt = (sel) => { const el = $(sel); return el ? (el.textContent || "").trim() : ""; };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

window.eval(appjs);
await sleep(150);

// 1) 授权过期首屏（user_id 仍在快照里，最容易误判成已授权）
check("过期状态标题为未授权", txt("#authPanelTitle") === "未授权", txt("#authPanelTitle"));
check("过期状态可重新登录", $("#loginButton").disabled === false);
check("过期状态退出禁用", $("#logoutButton").disabled === true);
check("过期状态文案", txt("#authDetailStatus") === "已过期，需重新登录", txt("#authDetailStatus"));

// 2) 点登录 → start 被调用、弹窗导航
$("#loginButton").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(150);
const start = calls.find((c) => c.method === "POST" && c.path === "/auth/codefree/start");
check("调用 start", !!start);
check("弹窗被导航", navigations.some((u) => u.includes("login/oauth/authorize")),
  "open=" + JSON.stringify(opened) + " nav=" + JSON.stringify(navigations));
check("提示已发起", txt("#authMessage").includes("弹窗"), txt("#authMessage"));

// 3) 轮询：先 1 次 completed=false，再置 true，应停止轮询并刷新健康状态
await sleep(2300); // 第一个 2s 周期
check("已开始轮询", statusPolls >= 1, "polls=" + statusPolls);
check("轮询带 state", calls.some((c) => c.path.includes("status?state=st-42")),
  JSON.stringify(calls.filter((c) => c.path.includes("status")).slice(0, 2)));
statusCompleted = true;
authorized = true;
await sleep(2300); // 下一个周期应命中 completed 并停止
const pollsAtStop = statusPolls;
check("命中 completed 后停止轮询", await (async () => {
  await sleep(2300);
  return statusPolls === pollsAtStop;
})(), "polls=" + statusPolls);
check("登录后按钮翻转", $("#loginButton").disabled === true && $("#logoutButton").disabled === false,
  "login=" + $("#loginButton").disabled + " logout=" + $("#logoutButton").disabled);
check("用户已脱敏", txt("#authUser") === "a***6", txt("#authUser"));
check("登录后状态字为已授权", txt("#authDetailStatus") === "已授权", txt("#authDetailStatus"));

// 4) 粘贴完成：授权页只给回调 URL 时的兜底路径（§16.3 第 5 条）
const pasteBox = $("#authPasteInput");
check("粘贴框存在", !!pasteBox && !!$("#authPasteButton"));

// 4a) 空输入不发请求
pasteBox.value = "   ";
$("#authPasteButton").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(120);
check("空输入不发请求", pasteRequests.length === 0, JSON.stringify(pasteRequests));

// 4b) 失败路径把服务端错误原文显示出来
authorized = true; // 让健康检查看起来已授权，验证错误分支仍会改文案
pasteBox.value = "http://127.0.0.1:7864/oauth2callback?code=bad-code";
$("#authPasteButton").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(150);
check("失败提示原文", txt("#authMessage").includes("没有找到授权码"), txt("#authMessage"));

// 4c) 成功路径：带 state + 原文，成功后清空输入
pasteBox.value = "http://127.0.0.1:7864/oauth2callback?from=codefree-o&randomCode=ab12&code=good-code";
$("#authPasteButton").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(200);
const okPaste = pasteRequests.find((b) => String(b.input || "").includes("good-code"));
check("调用 complete", !!okPaste, JSON.stringify(pasteRequests));
check("complete 带 state", !!okPaste && okPaste.state === "st-42", okPaste && okPaste.state);
check("成功后清空输入", pasteBox.value === "", JSON.stringify(pasteBox.value));
check("成功后提示", txt("#authMessage").includes("授权成功"), txt("#authMessage"));

// 5) 退出
$("#logoutButton").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(200);
check("调用 logout", calls.some((c) => c.method === "POST" && c.path === "/auth/codefree/logout"));
check("退出后回到未授权", txt("#authDetailStatus") === "未登录", txt("#authDetailStatus"));
check("退出后提示", txt("#authMessage").includes("已退出"), txt("#authMessage"));

// 6) 无控制台错误
check("无控制台错误", errors.length === 0, errors.join(" | "));

const failed = results.filter((r) => !r.ok);
for (const r of results) console.log((r.ok ? "PASS " : "FAIL ") + r.name + (r.ok ? "" : "  <- " + r.detail));
console.log("\n" + (results.length - failed.length) + "/" + results.length + " 通过");
dom.window.close();
process.exit(failed.length ? 1 : 0);
