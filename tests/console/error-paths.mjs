// 控制台异常路径测试：jsdom + 受控 fetch 桩，专测"正常路径不会经过"的分支。
//
// 为什么单独一个文件：smoke.mjs 的 48 项几乎全是 happy path，异常处理（503、5xx、
// 网络失败、流中断、SSE 半帧、上游 error 帧、Markdown XSS）没有一行断言。这些分支
// 恰恰是用户来报障时唯一经过的代码，坏了也没人知道。覆盖：
//   1) /healthz 503 degraded → 标题/状态字/在线指示全部转异常，页面不崩；
//   2) 概览数据端点 500 → 展示"加载失败：<上游原因>"，不是空白；
//   3) chat 流里的 {"error":{...}} 帧 → 正文追加"[上游错误] …"，不能静默吞；
//   4) 用户点"中止" → 正文追加"[已中止]"，发送/中止按钮复位；
//   5) Markdown 渲染不可注入 HTML（<img onerror> 必须被转义）；
//   6) SSE 的 CRLF 跨 chunk（`\r` 与 `\n` 分属两块）仍能正确切帧；
//   7) 流结束时没有空行的"半帧"也要处理；
//   8) fetch 直接抛 TypeError（断网/网关没起） → 显示"请求失败：网络错误：…"。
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
window.TextEncoder = TextEncoder;
window.TextDecoder = TextDecoder;
window.ReadableStream = ReadableStream;

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok: !!ok, detail: detail === undefined ? "" : String(detail) });
}

function json(body, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

// SSE 桩：chunks 原样写入；keepOpen=true 时保持连接，收到 abort 才以 AbortError 结束。
function sse(chunks, init, keepOpen) {
  const enc = new TextEncoder();
  return new ReadableStream({
    start(c) {
      for (const s of chunks) c.enqueue(enc.encode(s));
      if (!keepOpen) {
        c.close();
        return;
      }
      if (init.signal) {
        init.signal.addEventListener("abort", () => {
          try { c.error(new window.DOMException("Aborted", "AbortError")); } catch (e) { /* 已关闭 */ }
        });
      }
    },
  });
}

const calls = [];
let chatCalls = 0;

window.fetch = async (path, init = {}) => {
  calls.push({ path: String(path), method: (init.method || "GET").toUpperCase() });
  const p = String(path);

  if (p === "/healthz") {
    // 503 + degraded：真实网关数据库不可用时的对外状态。
    return json({
      status: "degraded", database: "error", auth_mode: "oauth", auth_status: "missing",
      auth_user_id: "", response_retention: "168h", concurrency: { active: 0, limit: 8 },
      gateway_auth_required: false,
    }, 503);
  }
  if (p === "/console/api/model-usage") {
    return json({ error: { message: "boom: usage table locked" } }, 500);
  }
  if (p === "/console/api/request-history") return json({ data: [] });
  if (p === "/console/api/models" || p === "/v1/models") {
    return json({ object: "list", data: [{ id: "deepseek-v4", display_name: "DeepSeek V4", context_window: 128000 }] });
  }
  if (p === "/console/api/aliases") return json({ aliases: {}, supported: ["deepseek-v4"] });
  if (p === "/console/api/responses" && (init.method || "GET") === "GET") return json({ data: [] });

  // 注意顺序：chat 分支必须在 `/console/api/` 泛型兜底之前，否则会被兜底截获。
  if (p === "/console/api/chat/completions") {
    chatCalls += 1;
    if (chatCalls === 1) {
      // 上游中途失败：网关在流里发一帧 error（没有 choices）。
      return new Response(sse([
        'data: {"choices":[{"delta":{"content":"半截"}}]}\n\n',
        'data: {"error":{"type":"upstream_stream_error","message":"upstream exploded"}}\n\n',
      ], init), { status: 200, headers: { "Content-Type": "text/event-stream" } });
    }
    if (chatCalls === 2) {
      // 永不结束的流，等用户点"中止"。
      return new Response(sse(['data: {"choices":[{"delta":{"content":"慢"}}]}\n\n'], init, true),
        { status: 200, headers: { "Content-Type": "text/event-stream" } });
    }
    if (chatCalls === 3) {
      // Markdown 注入尝试：必须被转义成文本。
      return new Response(sse([
        'data: {"choices":[{"delta":{"content":"<img src=x onerror=\\"window.__xss=1\\">"}}]}\n\n',
        "data: [DONE]\n\n",
      ], init), { status: 200, headers: { "Content-Type": "text/event-stream" } });
    }
    if (chatCalls === 4) {
      // CRLF 跨 chunk：`\r` 在第一块末尾，`\n` 在第二块开头，第三块才是空行。
      return new Response(sse([
        'data: {"choices":[{"delta":{"content":"跨块"}}]}\r',
        "\n\r\n",
        'data: {"choices":[{"delta":{"content":"正常"}}]}\r\n\r\n',
        "data: [DONE]\r\n\r\n",
      ], init), { status: 200, headers: { "Content-Type": "text/event-stream" } });
    }
    if (chatCalls === 5) {
      // 半帧收尾：最后一帧没有空行，流就结束了。
      return new Response(sse([
        'data: {"choices":[{"delta":{"content":"收尾"}}]}',
      ], init), { status: 200, headers: { "Content-Type": "text/event-stream" } });
    }
    // 断网：fetch 本身抛 TypeError。
    throw new TypeError("Failed to fetch");
  }
  if (p.startsWith("/console/api/")) return json({ data: [] });
  return json({ error: { message: "unexpected " + p } }, 404);
};

window.open = () => ({ close() {}, closed: false, location: { assign() {} } });
window.HTMLDialogElement.prototype.showModal = function () { this.open = true; };
window.HTMLDialogElement.prototype.close = function () { this.open = false; };
window.confirm = () => true;

window.eval(appjs);

const $ = (s) => window.document.querySelector(s);
const txt = (s) => { const el = $(s); return el ? (el.textContent || "").trim() : ""; };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
await sleep(150);

// 1) /healthz 503：api() 对非 2xx 抛错，页面必须落到"无法连接网关"而不是静默空白。
check("健康异常标题", txt("#healthTitle") === "无法连接网关", txt("#healthTitle"));
check("健康异常状态字", txt("#healthChip") === "离线", txt("#healthChip"));
check("在线指示转异常", $("#liveIndicator").classList.contains("is-bad"), $("#liveIndicator").className);
check("健康异常原因可见", txt("#healthNote").includes("degraded"), txt("#healthNote"));

// 2) 概览数据端点 500
check("用量加载失败可见", txt("#modelUsage").includes("加载失败") && txt("#modelUsage").includes("boom"),
  txt("#modelUsage"));

// 3) chat 流内 error 帧
$('.nav-item[data-view="chat"]').dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
check("chat 模型已填充", $("#chatModel").options.length > 0, String($("#chatModel").options.length));
$("#chatUser").value = "触发错误";
$("#chatForm").dispatchEvent(new window.Event("submit", { bubbles: true, cancelable: true }));
await sleep(200);
check("error 帧不被吞", txt("#chatContent").includes("[上游错误]") && txt("#chatContent").includes("upstream exploded"),
  JSON.stringify(txt("#chatContent")));
check("error 帧保留已收到正文", txt("#chatContent").includes("半截"), JSON.stringify(txt("#chatContent")));

// 4) 中止
$("#chatUser").value = "慢请求";
$("#chatForm").dispatchEvent(new window.Event("submit", { bubbles: true, cancelable: true }));
await sleep(120);
$("#chatAbort").dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
await sleep(150);
check("中止提示", txt("#chatContent").includes("[已中止]"), JSON.stringify(txt("#chatContent")));
check("中止后按钮复位", $("#chatSend").disabled === false && $("#chatAbort").disabled === true,
  "send=" + $("#chatSend").disabled + " abort=" + $("#chatAbort").disabled);

// 5) Markdown XSS
$("#chatMarkdownToggle").checked = true;
$("#chatUser").value = "注入";
$("#chatForm").dispatchEvent(new window.Event("submit", { bubbles: true, cancelable: true }));
await sleep(200);
const rendered = $("#chatContentRendered");
check("Markdown 视图已开启", rendered && rendered.hidden === false);
check("XSS 未执行", window.__xss === undefined, String(window.__xss));
check("XSS 被转义", rendered && !rendered.innerHTML.includes("<img"), rendered && rendered.innerHTML);
check("XSS 文本仍可见", rendered && rendered.textContent.includes("<img"), rendered && rendered.textContent);

// 6) CRLF 跨 chunk
$("#chatMarkdownToggle").checked = false;
$("#chatUser").value = "跨块";
$("#chatForm").dispatchEvent(new window.Event("submit", { bubbles: true, cancelable: true }));
await sleep(200);
check("CRLF 跨块仍能切帧", txt("#chatContent") === "跨块正常", JSON.stringify(txt("#chatContent")));

// 7) 半帧收尾
$("#chatUser").value = "半帧";
$("#chatForm").dispatchEvent(new window.Event("submit", { bubbles: true, cancelable: true }));
await sleep(200);
check("流结束处理半帧", txt("#chatContent").includes("收尾"), JSON.stringify(txt("#chatContent")));

// 8) fetch 抛 TypeError
$("#chatUser").value = "断网";
$("#chatForm").dispatchEvent(new window.Event("submit", { bubbles: true, cancelable: true }));
await sleep(200);
check("断网提示", txt("#chatContent").includes("请求失败") && txt("#chatContent").includes("Failed to fetch"),
  JSON.stringify(txt("#chatContent")));

check("无控制台错误", errors.length === 0, errors.join(" | "));

const failed = results.filter((r) => !r.ok);
for (const r of results) console.log((r.ok ? "PASS " : "FAIL ") + r.name + (r.ok ? "" : "  <- " + r.detail));
console.log("\n" + (results.length - failed.length) + "/" + results.length + " 通过");
dom.window.close();
process.exit(failed.length ? 1 : 0);
