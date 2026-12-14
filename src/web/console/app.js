/* CodeFree 2API 控制台逻辑
 * 设计依据：《设计与实现文档》§16.2~§16.7。
 * 无框架、无构建链：IIFE + strict mode，源文件即运行文件。
 */
(function () {
  "use strict";

  // ── 基础工具 ──────────────────────────────────────────────
  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

  function escapeHTML(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function setText(el, v) { if (el) el.textContent = v == null ? "--" : String(v); }

  function fmtTime(iso) {
    if (!iso) return "--";
    const d = new Date(iso);
    // 未启用保留策略时后端发的是 Go 零值（0001-01-01T00:00:00Z），按"无"显示，
    // 不能把它渲染成 0001-01-01 08:00:00。
    if (isNaN(d.getTime()) || d.getFullYear() < 2000) return "--";
    const p = (n) => String(n).padStart(2, "0");
    return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate()) +
      " " + p(d.getHours()) + ":" + p(d.getMinutes()) + ":" + p(d.getSeconds());
  }

  function origin() {
    // setup 命令展示用：localhost 归一化为 127.0.0.1（§16.7 落地清单第 6 条）
    const o = location.origin;
    return o.replace("//localhost", "//127.0.0.1");
  }

  let toastTimer = 0;
  function toast(msg, kind) {
    const el = $("#toast");
    if (!el) return;
    el.textContent = msg;
    el.className = "toast" + (kind === "bad" ? " is-bad" : kind === "ok" ? " is-ok" : "");
    el.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { el.hidden = true; }, kind === "bad" ? 5000 : 3500);
  }

  async function copyText(text) {
    try {
      await navigator.clipboard.writeText(text);
      toast("已复制", "ok");
    } catch (e) {
      toast("复制失败：" + e.message, "bad");
    }
  }

  // ── 状态 ─────────────────────────────────────────────────
  const state = {
    view: "overview",
    models: [],
    aliases: {},
    // supported 是后端给的"可用目标模型 ID"白名单，仅用于渲染目标输入的候选提示。
    supported: [],
    health: null,
    history: { items: [], cursor: null, done: false },
    chatAbort: null,
    respAbort: null,
  };

  // ── API ──────────────────────────────────────────────────
  async function api(path, opts) {
    const init = Object.assign({ headers: {} }, opts || {});
    if (init.body != null && typeof init.body !== "string") {
      init.headers["Content-Type"] = "application/json";
      init.body = JSON.stringify(init.body);
    }
    let res;
    try {
      res = await fetch(path, init);
    } catch (e) {
      if (e.name === "AbortError") throw e;
      throw new Error("网络错误：" + e.message);
    }
    const text = await res.text();
    let data = null;
    if (text) {
      try { data = JSON.parse(text); } catch (e) { data = null; }
    }
    if (!res.ok) {
      const msg = (data && data.error && (data.error.message || data.error.code)) ||
        (data && data.detail) || (data && data.message) || text.slice(0, 200) || res.statusText;
      const err = new Error(msg);
      err.status = res.status;
      throw err;
    }
    return data;
  }

  // ── 主题（cookie console-theme + body.theme-dark）─────────
  function readCookie(name) {
    const m = document.cookie.match(new RegExp("(?:^|; )" + name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "=([^;]*)"));
    return m ? decodeURIComponent(m[1]) : "";
  }

  function writeCookie(name, value) {
    document.cookie = name + "=" + encodeURIComponent(value) + "; path=/; max-age=31536000; samesite=strict";
  }

  function applyTheme(dark) {
    document.documentElement.classList.toggle("theme-dark", dark);
    document.body.classList.toggle("theme-dark", dark);
    const label = $("#themeLabel");
    if (label) label.textContent = dark ? "浅色" : "深色";
    writeCookie("console-theme", dark ? "dark" : "light");
  }

  function initTheme() {
    const saved = readCookie("console-theme");
    applyTheme(saved === "dark");
    const btn = $("#themeToggle");
    if (btn) {
      btn.addEventListener("click", () => {
        applyTheme(!document.body.classList.contains("theme-dark"));
      });
    }
  }

  // ── 路由（hash 即视图名）──────────────────────────────────
  const VIEW_META = {
    overview: { crumb: "监控", title: "概览" },
    history: { crumb: "监控", title: "响应历史" },
    chat: { crumb: "调试", title: "多轮对话" },
    responses: { crumb: "调试", title: "任务调用" },
    auth: { crumb: "配置", title: "授权管理" },
    models: { crumb: "配置", title: "模型管理" },
    tools: { crumb: "配置", title: "接入管理" },
    settings: { crumb: "配置", title: "系统设置" },
    about: { crumb: "配置", title: "关于软件" },
  };

  // 多轮对话与任务调用共用一个"调试台"视图：导航只有一个入口，
  // 页面内用两个 tab 切换。view 仍是路由单位（#chat / #responses 可直达、可分享），
  // 只是渲染时都落到 #view-chat，再按 view 显示对应面板。
  function debugBaseView(view) {
    return view === "responses" ? "chat" : view;
  }

  function syncDebugPanel(view) {
    const chatPanel = $("#debugChatPanel");
    const respPanel = $("#debugResponsesPanel");
    if (!chatPanel || !respPanel) return;
    chatPanel.hidden = view !== "chat";
    respPanel.hidden = view !== "responses";
    $$("[data-debug-tab]").forEach((tab) => {
      tab.classList.toggle("is-active", tab.dataset.debugTab === view);
    });
  }

  const ON_ENTER = {};

  function switchView(view) {
    if (!VIEW_META[view]) view = "overview";
    state.view = view;
    const base = debugBaseView(view);
    $$(".view").forEach((el) => el.classList.toggle("is-active", el.id === "view-" + base));
    $$(".nav-item").forEach((el) => el.classList.toggle("is-active", el.dataset.view === base));
    syncDebugPanel(view);
    const meta = VIEW_META[view];
    setText($("#viewCrumb"), meta.crumb);
    setText($("#viewTitle"), meta.title);
    document.title = "CodeFree 2API 控制台 · " + meta.title;
    document.body.classList.remove("nav-open");
    if (location.hash !== "#" + view) {
      history.replaceState(null, "", "#" + view);
    }
    const fn = ON_ENTER[view];
    if (fn) fn();
  }

  function initRouter() {
    $$(".nav-item").forEach((btn) => {
      btn.addEventListener("click", () => switchView(btn.dataset.view));
    });
    $$("[data-debug-tab]").forEach((tab) => {
      tab.addEventListener("click", () => switchView(tab.dataset.debugTab));
    });
    window.addEventListener("hashchange", () => {
      const hash = location.hash.slice(1);
      if (hash) switchView(hash);
    });
    const menu = $("#menuButton");
    if (menu) menu.addEventListener("click", () => document.body.classList.toggle("nav-open"));
    document.addEventListener("click", (ev) => {
      if (!document.body.classList.contains("nav-open")) return;
      if (ev.target.closest("#sidebar") || ev.target.closest("#menuButton")) return;
      document.body.classList.remove("nav-open");
    });
    document.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape") document.body.classList.remove("nav-open");
    });
  }

  // ── 手写 Markdown 渲染器（先全量转义，再解析；§16.6）──────
  const PH_B = "\uE000B";
  const PH_I = "\uE000I";
  const PH_END = "\uE000";

  function renderInline(text) {
    // 先整体转义，再把行内代码替换为占位符（占位符内已是转义后的文本）
    let s = escapeHTML(text);
    s = s.replace(/`([^`]+)`/g, (_, code) => PH_I + code + PH_END);
    s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g,
      '<a href="$2" rel="noopener noreferrer" target="_blank">$1</a>');
    s = s.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
    s = s.replace(/(^|[\s(])\*([^*\n]+)\*/g, "$1<em>$2</em>");
    s = s.replace(/~~([^~]+)~~/g, "<del>$1</del>");
    return s;
  }

  function renderMarkdown(src) {
    const blocks = [];
    const lines = String(src == null ? "" : src).replace(/\r\n/g, "\n").split("\n");
    let out = [];
    let i = 0;

    const flushParagraph = (buf) => {
      if (!buf.length) return;
      out.push("<p>" + renderInline(buf.join("\n")).replace(/\n/g, "<br>") + "</p>");
      buf.length = 0;
    };
    const para = [];

    while (i < lines.length) {
      const line = lines[i];

      // 围栏代码块
      const fence = line.match(/^```([\w+-]*)\s*$/);
      if (fence) {
        flushParagraph(para);
        const lang = fence[1] || "";
        const code = [];
        i++;
        while (i < lines.length && !/^```\s*$/.test(lines[i])) {
          code.push(lines[i]);
          i++;
        }
        i++;
        blocks.push('<pre><code' + (lang ? ' class="language-' + escapeHTML(lang) + '"' : "") + ">" +
          escapeHTML(code.join("\n")) + "</code></pre>");
        out.push(PH_B + (blocks.length - 1) + PH_END);
        continue;
      }

      // 标题
      const h = line.match(/^(#{1,6})\s+(.*)$/);
      if (h) {
        flushParagraph(para);
        const lv = h[1].length;
        out.push("<h" + lv + ">" + renderInline(h[2]) + "</h" + lv + ">");
        i++;
        continue;
      }

      // 分隔线
      if (/^\s*([-*_])\1{2,}\s*$/.test(line)) {
        flushParagraph(para);
        out.push("<hr>");
        i++;
        continue;
      }

      // 引用块
      if (/^\s*>\s?/.test(line)) {
        flushParagraph(para);
        const quote = [];
        while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
          quote.push(lines[i].replace(/^\s*>\s?/, ""));
          i++;
        }
        out.push("<blockquote>" + renderMarkdown(quote.join("\n")) + "</blockquote>");
        continue;
      }

      // 表格（| a | b | + 分隔行）
      if (/^\s*\|.*\|\s*$/.test(line) && i + 1 < lines.length &&
        /^\s*\|(\s*:?-+:?\s*\|)+\s*$/.test(lines[i + 1])) {
        flushParagraph(para);
        const header = splitRow(line);
        const aligns = splitRow(lines[i + 1]).map((c) =>
          /^:-+:$/.test(c.trim()) ? "center" : /^-+:$/.test(c.trim()) ? "right" : "left");
        i += 2;
        const rows = [];
        while (i < lines.length && /^\s*\|.*\|\s*$/.test(lines[i])) {
          rows.push(splitRow(lines[i]));
          i++;
        }
        let html = "<table><thead><tr>";
        header.forEach((c, k) => {
          html += '<th style="text-align:' + (aligns[k] || "left") + '">' + renderInline(c.trim()) + "</th>";
        });
        html += "</tr></thead><tbody>";
        rows.forEach((r) => {
          html += "<tr>";
          header.forEach((_, k) => {
            html += '<td style="text-align:' + (aligns[k] || "left") + '">' + renderInline((r[k] || "").trim()) + "</td>";
          });
          html += "</tr>";
        });
        out.push(html + "</tbody></table>");
        continue;
      }

      // 列表
      const li = line.match(/^(\s*)([-*+]|\d+\.)\s+(.*)$/);
      if (li) {
        flushParagraph(para);
        const ordered = /\d+\./.test(li[2]);
        const items = [];
        while (i < lines.length) {
          const m = lines[i].match(/^(\s*)([-*+]|\d+\.)\s+(.*)$/);
          if (!m || /\d+\./.test(m[2]) !== ordered) break;
          let text = m[3];
          i++;
          // 续行合并（缩进）
          while (i < lines.length && /^\s{2,}\S/.test(lines[i]) && !/^\s*([-*+]|\d+\.)\s+/.test(lines[i])) {
            text += " " + lines[i].trim();
            i++;
          }
          items.push("<li>" + renderInline(text) + "</li>");
        }
        out.push("<" + (ordered ? "ol" : "ul") + ">" + items.join("") + "</" + (ordered ? "ol" : "ul") + ">");
        continue;
      }

      if (/^\s*$/.test(line)) {
        flushParagraph(para);
        i++;
        continue;
      }

      para.push(line);
      i++;
    }
    flushParagraph(para);

    let html = out.join("\n");
    // 行内代码 → <code>，再回填代码块。两步都用占位符，避免二次解析。
    html = html.replace(/\uE000I([\s\S]*?)\uE000/g, (_, code) => "<code>" + code + "</code>");
    html = html.replace(new RegExp(PH_B + "(\\d+)" + PH_END, "g"), (_, idx) => blocks[Number(idx)] || "");
    return html;
  }

  function splitRow(line) {
    return line.trim().replace(/^\|/, "").replace(/\|$/, "").split("|").map((c) => c.replace(/\\\|/g, "|"));
  }

  // ── 手写 SSE 客户端（fetch + ReadableStream；§16.4）────────
  function parseSSEBlock(block) {
    let event = "message";
    let id = null;
    const data = [];
    block.split("\n").forEach((line) => {
      if (!line || line.startsWith(":")) return;
      const idx = line.indexOf(":");
      const field = idx === -1 ? line : line.slice(0, idx);
      let value = idx === -1 ? "" : line.slice(idx + 1);
      if (value.startsWith(" ")) value = value.slice(1);
      if (field === "event") event = value;
      else if (field === "data") data.push(value);
      else if (field === "id") id = value;
    });
    if (!data.length) return null;
    const payload = data.join("\n");
    // OpenAI Responses 的规范帧带 `event:` 行；被代理剥掉时从 data.type 回退——
    // 否则页面把 response.* 全当成 message，正文永远不更新（看起来像“卡住”）。
    if (event === "message") {
      try {
        const obj = JSON.parse(payload);
        if (obj && typeof obj.type === "string") event = obj.type;
      } catch (e) { /* 非 JSON 的 data 保持 message */ }
    }
    return { event: event, id: id, data: payload };
  }

  async function readSSE(response, onEvent) {
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      // 归一化必须作用在整个 buffer 上：`\r` 可能落在 chunk 末尾、`\n` 落在下一
      // chunk 开头，对每个 chunk 单独 replace 会漏掉这种跨块 CRLF，导致 `\n\n`
      // 边界永远找不到、整段流在结束时被当成一帧解析。
      buffer = buffer.replace(/\r\n/g, "\n");
      let boundary;
      while ((boundary = buffer.indexOf("\n\n")) >= 0) {
        const block = buffer.slice(0, boundary);
        buffer = buffer.slice(boundary + 2);
        const ev = parseSSEBlock(block);
        if (ev) await onEvent(ev);
      }
    }
    buffer += decoder.decode();
    if (buffer.trim()) {
      const ev = parseSSEBlock(buffer.replace(/\r\n/g, "\n"));
      if (ev) await onEvent(ev);
    }
  }

  function fmtRetention(raw) {
    if (!raw) return "--";
    const m = String(raw).match(/^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/);
    if (!m) return String(raw);
    const h = Number(m[1] || 0);
    const min = Number(m[2] || 0);
    if (h >= 24 && h % 24 === 0 && min === 0) return (h / 24) + " 天";
    if (h > 0 && min === 0) return h + " 小时";
    if (h > 0) return h + " 小时 " + min + " 分";
    if (min > 0) return min + " 分钟";
    return String(raw);
  }

  // ── 概览 ─────────────────────────────────────────────────
  async function loadHealth() {
    try {
      const h = await api("/healthz");
      state.health = h;
      const ok = (h.status || "ok") === "ok";
      const chip = $("#healthChip");
      if (chip) { chip.textContent = ok ? "正常" : String(h.status); chip.className = "chip " + (ok ? "ok" : "bad"); }
      setText($("#healthTitle"), ok ? "服务运行中" : "服务异常");
      setText($("#databaseStatus"), h.database || "--");
      setText($("#authMode"), h.auth_mode || "未配置");
      setText($("#aboutAuthMode"), h.auth_mode || "未配置");
      setText($("#authStatus"), authStatusLabel(h.auth_status));
      setText($("#authExpiry"), h.auth_expires_at ? fmtTime(h.auth_expires_at) : "--");
      setText($("#retentionValue"), h.response_retention || "--");
      setText($("#retentionFriendly"), fmtRetention(h.response_retention));
      const conc = h.concurrency || {};
      setText($("#concurrencyActive"), conc.active != null ? conc.active : "--");
      setText($("#concurrencyLimit"), conc.limit != null ? "/ 上限 " + conc.limit : "/ 上限 --");

      const live = $("#liveIndicator");
      if (live) {
        live.classList.toggle("is-ok", ok);
        live.classList.toggle("is-bad", !ok);
        const label = live.querySelector("span");
        if (label) label.textContent = ok ? "在线" : "异常";
      }
      setText($("#healthNote"), h.gateway_auth_required
        ? "网关鉴权已开启：请求需携带 Bearer 令牌。"
        : "网关鉴权未开启：本机任意 Bearer 令牌都能通过。");

      renderAuthView(h);
    } catch (e) {
      const chip = $("#healthChip");
      if (chip) { chip.textContent = "离线"; chip.className = "chip bad"; }
      setText($("#healthTitle"), "无法连接网关");
      setText($("#healthNote"), e.message);
      const live = $("#liveIndicator");
      if (live) { live.classList.remove("is-ok"); live.classList.add("is-bad"); }
    }
  }

  // authStatusLabel 把网关的授权状态字翻成中文。
  //
  // 状态字是**契约**（原版用 missing / authorized / expired，§18.3），不能为了好看改值；
  // 这里只做展示层映射，未知状态原样透出，避免"网关升级了前端却没跟上"时把状态吞掉。
  function authStatusLabel(status) {
    const key = String(status || "").toLowerCase();
    const labels = {
      missing: "未登录",
      unauthorized: "未登录",
      unauthenticated: "未登录",
      authorized: "已授权",
      valid: "已授权",
      expired: "已过期，需重新登录",
      environment: "环境变量凭据",
    };
    return labels[key] || status || "未登录";
  }

  function maskUser(id) {
    if (!id) return "--";
    const s = String(id);
    return s.length <= 2 ? s : s[0] + "***" + s[s.length - 1];
  }

  function renderAuthView(h) {
    const authState = (h.auth_status || "").toLowerCase();
    // environment = 凭据来自环境变量，同样"能用"，不能当未授权把登录按钮点亮。
    // expired 是明确失效：此时快照里仍带 auth_user_id（`auth.go` 的过期分支保留它），
    // 不能用"有 user_id"兜底，否则页面显示"已授权"并把登录按钮禁用，用户无法重新登录。
    const authorized = authState === "authorized" || authState === "valid" ||
      authState === "environment" || (authState === "" && !!h.auth_user_id);
    setText($("#authUser"), h.auth_user_id ? maskUser(h.auth_user_id) : "--");
    setText($("#authRefreshExpiry"), h.auth_refresh_expires_at ? fmtTime(h.auth_refresh_expires_at) : "--");
    setText($("#authDetailStatus"), authStatusLabel(h.auth_status || (authorized ? "authorized" : "unauthorized")));
    setText($("#authPanelTitle"), authorized ? "已授权" : "未授权");
    setText($("#authPanelText"), authorized
      ? "网关已保存授权，并会在访问令牌到期前自动刷新；无需重启服务。"
      : "点击下方按钮，在弹窗中完成研发云登录；完成后本页会自动刷新。");
    const login = $("#loginButton");
    const logout = $("#logoutButton");
    if (login) login.disabled = authorized;
    if (logout) logout.disabled = !authorized;
  }

  function renderBars(items) {
    const bars = $("#concurrencyBars");
    const axis = $("#concurrencyAxis");
    if (!bars || !axis) return;
    bars.innerHTML = "";
    axis.innerHTML = "";
    if (!items || !items.length) {
      setText($("#concurrencyPeak"), "近 1 小时无请求");
      return;
    }
    const max = Math.max.apply(null, items.map((x) => Number(x.count) || 0)) || 1;
    items.forEach((x) => {
      const span = document.createElement("span");
      const h = Math.max(2, Math.round((Number(x.count) || 0) / max * 100));
      span.style.height = h + "%";
      if ((Number(x.count) || 0) === max) span.classList.add("is-peak");
      bars.appendChild(span);
    });
    const first = document.createElement("span");
    first.textContent = shortClock(items[0].bucket);
    const last = document.createElement("span");
    last.textContent = shortClock(items[items.length - 1].bucket);
    axis.appendChild(first);
    axis.appendChild(last);
    setText($("#concurrencyPeak"), "峰值 " + max + " 次 / 5 分钟 · 近 1 小时");
  }

  function shortClock(v) {
    if (!v) return "";
    const d = new Date(v);
    if (isNaN(d.getTime())) return String(v).slice(-5);
    return String(d.getHours()).padStart(2, "0") + ":" + String(d.getMinutes()).padStart(2, "0");
  }

  async function loadActivity() {
    const box = $("#recentActivity");
    try {
      const r = await api("/console/api/responses?limit=5");
      const items = (r && r.data) || [];
      if (!items.length) { box.innerHTML = '<div class="activity-empty">暂无记录</div>'; return; }
      box.innerHTML = items.map((it) =>
        '<div class="activity-row is-clickable" data-detail="' + escapeHTML(it.id || "") + '">' +
        '<span class="chip ' + (it.status === "completed" ? "ok" : "") + '">' +
        escapeHTML(it.status || "-") + "</span>" +
        '<span class="id">' + escapeHTML(it.id || "") + "</span>" +
        '<span class="model">' + escapeHTML(it.model || "") + "</span></div>").join("");
    } catch (e) {
      box.innerHTML = '<div class="activity-empty">加载失败：' + escapeHTML(e.message) + "</div>";
    }
  }

  async function loadUsage() {
    const box = $("#modelUsage");
    try {
      const r = await api("/console/api/model-usage");
      const items = (r && r.data) || [];
      if (!items.length) { box.innerHTML = '<div class="activity-empty">暂无用量</div>'; return; }
      const max = Math.max.apply(null, items.map((x) => Number(x.count) || 0)) || 1;
      box.innerHTML = items.map((it) => {
        const w = Math.max(2, Math.round((Number(it.count) || 0) / max * 100));
        return '<div class="usage-row"><span class="name">' + escapeHTML(it.model || "-") +
          '</span><span class="track"><i style="width:' + w + '%"></i></span>' +
          '<span class="count">' + (Number(it.count) || 0) + "</span></div>";
      }).join("");
    } catch (e) {
      box.innerHTML = '<div class="activity-empty">加载失败：' + escapeHTML(e.message) + "</div>";
    }
  }

  // ── 上游额度 ─────────────────────────────────────────────
  // token 数量级很大（亿级），页面一律用「万/亿」说话；精确值留在 title 里。
  function fmtTokens(n) {
    const v = Number(n) || 0;
    if (v >= 1e8) return (v / 1e8).toFixed(2) + " 亿";
    if (v >= 1e4) return (v / 1e4).toFixed(1) + " 万";
    return String(v);
  }

  // 上游窗口状态 → 徽章文案与配色。
  function quotaWindowBadge(status) {
    switch (String(status || "").toUpperCase()) {
      case "ACTIVE": return { text: "计时中", cls: "ok" };
      case "EXHAUSTED": return { text: "已耗尽", cls: "bad" };
      case "NOT_STARTED": return { text: "未开始", cls: "" };
      default: return { text: status || "未知", cls: "" };
    }
  }

  // 整体状态 → 徽章。BYPASSED 分「非工作时段」和「VIP」两种，说清楚为什么不被拦。
  function quotaStateBadge(q) {
    if (!q) return { text: "不可用", cls: "warn" };
    const status = String(q.status || "").toUpperCase();
    const reason = String(q.reason || "").toUpperCase();
    if (status === "BYPASSED") {
      if (reason === "VIP") return { text: "VIP · 不限额", cls: "ok" };
      if (reason === "OUTSIDE_WORK_TIME") return { text: "非工作时段 · 不限额", cls: "" };
      return { text: "不限额", cls: "" };
    }
    if (status === "DEGRADED") return { text: "额度服务不可用", cls: "warn" };
    const exhausted = (q.five_hour && q.five_hour.status === "EXHAUSTED") ||
      (q.seven_day && q.seven_day.status === "EXHAUSTED");
    if (exhausted) return { text: "额度耗尽", cls: "bad" };
    return { text: "限额中", cls: "ok" };
  }

  function setChip(el, badge) {
    if (!el) return;
    el.textContent = badge.text;
    el.className = "chip" + (badge.cls ? " " + badge.cls : "");
  }

  // 本地时间；上游给的是带时区的 RFC3339，浏览器会自动换算。
  function fmtQuotaTime(v) {
    if (!v) return "";
    const d = new Date(v);
    if (isNaN(d.getTime())) return "";
    const p = (n) => String(n).padStart(2, "0");
    return p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " + p(d.getHours()) + ":" + p(d.getMinutes());
  }

  function renderQuotaWindow(w, label) {
    const used = Number(w.used) || 0;
    const limit = Number(w.limit) || 0;
    const pct = Number(w.usage_percent) || 0;
    const warnAt = Number(w.warning_percent) || 70;
    // 进度条按真实比例画，但视觉上封顶 100%：耗尽时不要撑破卡片。
    const width = Math.max(0, Math.min(100, limit > 0 ? (used / limit) * 100 : pct));
    const cls = pct >= 100 ? " is-bad" : pct >= warnAt ? " is-warn" : "";
    const badge = quotaWindowBadge(w.status);
    const reset = fmtQuotaTime(w.reset_at);
    const meta = [];
    if (w.status === "NOT_STARTED") meta.push("尚未开始计时");
    else meta.push("已用 " + pct + "%");
    if (reset) meta.push(reset + " 重置");
    return '<div class="quota-window">' +
      '<div class="quota-window-head"><span class="quota-window-name">' + escapeHTML(label) + "</span>" +
      '<span class="chip ' + badge.cls + '">' + escapeHTML(badge.text) + "</span>" +
      '<span class="quota-amount" title="' + used + " / " + limit + ' tokens">' +
      fmtTokens(used) + " / " + fmtTokens(limit) + "</span></div>" +
      '<div class="quota-track"><i class="' + cls.trim() + '" style="width:' + width.toFixed(1) + '%"></i></div>' +
      '<p class="quota-meta">' + escapeHTML(meta.join(" · ")) + "</p></div>";
  }

  async function loadQuota(force) {
    const box = $("#quotaWindows");
    const note = $("#quotaNote");
    if (!box) return;
    const btn = $("#quotaRefresh");
    if (btn && force) btn.disabled = true;
    try {
      const r = await api("/console/api/quota" + (force ? "?force=1" : ""));
      const q = r && r.quota;
      if (!r || !r.available || !q) {
        setText($("#quotaLevel"), "--");
        setChip($("#quotaState"), { text: r && r.reason === "unauthorized" ? "未授权" : "不可用", cls: "warn" });
        box.innerHTML = '<div class="quota-window is-empty">' +
          escapeHTML((r && r.message) || "暂时读不到上游额度") + "</div>";
        setText(note, r && r.reason === "unauthorized" ? "完成授权后即可在这里看到额度。" : "");
        return;
      }
      setText($("#quotaLevel"), q.level || "--");
      setChip($("#quotaState"), quotaStateBadge(q));
      box.innerHTML = renderQuotaWindow(q.five_hour || {}, "5 小时窗口") +
        renderQuotaWindow(q.seven_day || {}, "7 天窗口");
      // 说明行：生效时段 + 抓取时刻 + 升级提示。
      const parts = [];
      if (q.work_start && q.work_end) {
        parts.push("仅在 " + q.work_start + "–" + q.work_end + " 工作日生效");
      }
      const at = fmtQuotaTime(q.fetched_at);
      if (at) parts.push("更新于 " + at);
      if (q.grading_pending) parts.push("等级评定中");
      else if (q.can_upgrade) parts.push("可申请升级" + (q.next_level ? "到 " + q.next_level : ""));
      else if (q.next_level && q.next_upgrade_at) parts.push("下次可升级 " + fmtQuotaTime(q.next_upgrade_at));
      setText(note, parts.join(" · "));
    } catch (e) {
      setChip($("#quotaState"), { text: "读取失败", cls: "warn" });
      box.innerHTML = '<div class="quota-window is-empty">加载失败：' + escapeHTML(e.message) + "</div>";
      setText(note, "");
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  async function loadConcurrency() {
    try {
      const r = await api("/console/api/request-history");
      renderBars((r && r.data) || []);
    } catch (e) {
      setText($("#concurrencyPeak"), "请求分布加载失败：" + e.message);
    }
  }

  ON_ENTER.overview = () => { loadHealth(); loadActivity(); loadUsage(); loadConcurrency(); loadQuota(false); };
  // 刷新按钮绕过 20 秒缓存（上游额度查询要走完整签名，后端默认带缓存）。
  if ($("#quotaRefresh")) $("#quotaRefresh").addEventListener("click", () => loadQuota(true));

  // ── 响应历史 ─────────────────────────────────────────────
  function historyMatches(it) {
    const q = ($("#historySearch") && $("#historySearch").value || "").trim().toLowerCase();
    if (!q) return true;
    return String(it.id || "").toLowerCase().includes(q) || String(it.model || "").toLowerCase().includes(q);
  }

  function renderHistory() {
    const body = $("#historyRows");
    const items = state.history.items.filter(historyMatches);
    if (!items.length) {
      body.innerHTML = '<tr><td colspan="8" class="activity-empty">' +
        (state.history.items.length ? "无匹配记录" : "暂无记录") + "</td></tr>";
      $("#historyMore").hidden = state.history.done || state.history.items.length === 0;
      return;
    }
    body.innerHTML = items.map((it, idx) =>
      "<tr>" +
      '<td class="col-idx">' + (idx + 1) + "</td>" +
      '<td class="mono">' + escapeHTML(it.id || "") + "</td>" +
      "<td>" + escapeHTML(it.model || "-") + "</td>" +
      '<td><span class="chip ' + (it.status === "completed" ? "ok" : "") + '">' + escapeHTML(it.status || "-") + "</span></td>" +
      "<td>" + fmtTime(it.created_at) + "</td>" +
      "<td>" + fmtTime(it.expires_at) + "</td>" +
      '<td class="mono">' + escapeHTML(it.parent_response_id || "--") + "</td>" +
      '<td><button class="button button-ghost" data-detail="' + escapeHTML(it.id) + '" type="button">详情</button>' +
      '<button class="button button-danger" data-delete="' + escapeHTML(it.id) + '" type="button">删除</button></td>' +
      "</tr>").join("");
    $("#historyMore").hidden = state.history.done;
  }

  async function loadHistory(reset) {
    if (reset) {
      state.history = { items: [], cursor: null, done: false };
    }
    const q = state.history.cursor ? "&cursor=" + encodeURIComponent(state.history.cursor) : "";
    try {
      const r = await api("/console/api/responses?limit=50" + q);
      const items = (r && r.data) || [];
      state.history.items = state.history.items.concat(items);
      state.history.cursor = (r && r.next_cursor) || null;
      state.history.done = !state.history.cursor || items.length === 0;
      renderHistory();
    } catch (e) {
      $("#historyRows").innerHTML = '<tr><td colspan="8" class="activity-empty">加载失败：' + escapeHTML(e.message) + "</td></tr>";
    }
  }

  async function showDetail(id) {
    const dlg = $("#historyDialog");
    setText($("#historyDetailID"), id);
    setText($("#historyDetail"), "加载中…");
    dlg.showModal();
    try {
      const r = await api("/console/api/responses/" + encodeURIComponent(id));
      setText($("#historyDetail"), JSON.stringify(r, null, 2));
    } catch (e) {
      setText($("#historyDetail"), "加载失败：" + e.message);
    }
  }

  async function deleteResponse(id) {
    if (!confirm("删除这条响应，以及由它派生的后续响应？")) return;
    try {
      await api("/console/api/responses/" + encodeURIComponent(id), { method: "DELETE" });
      toast("已删除", "ok");
      loadHistory(true);
    } catch (e) {
      toast("删除失败：" + e.message, "bad");
    }
  }

  ON_ENTER.history = () => { if (!state.history.items.length) loadHistory(true); else renderHistory(); };

  function initHistory() {
    $("#refreshHistory").addEventListener("click", () => loadHistory(true));
    $("#historyMore").addEventListener("click", () => loadHistory(false));
    $("#historySearch").addEventListener("input", renderHistory);
    $("#historyClose").addEventListener("click", () => $("#historyDialog").close());
    $("#copyResponseID").addEventListener("click", () => copyText($("#historyDetailID").textContent || ""));
    $("#copyResponseJSON").addEventListener("click", () => copyText($("#historyDetail").textContent || ""));
    $("#recentActivity").addEventListener("click", (ev) => {
      const row = ev.target.closest("[data-detail]");
      if (row && row.dataset.detail) showDetail(row.dataset.detail);
    });
    $("#historyRows").addEventListener("click", (ev) => {
      const d = ev.target.closest("[data-detail]");
      if (d) return showDetail(d.dataset.detail);
      const del = ev.target.closest("[data-delete]");
      if (del) return deleteResponse(del.dataset.delete);
    });
  }

  // ── 模型目录与别名 ───────────────────────────────────────
  function fillModelSelects() {
    const opts = state.models.map((m) => '<option value="' + escapeHTML(m.id) + '">' +
      escapeHTML((m.display_name || m.name) ? (m.display_name || m.name) + "（" + m.id + "）" : m.id) + "</option>").join("");
    ["#chatModel", "#responseModel", "#integrationModel"].forEach((sel) => {
      const el = $(sel);
      if (!el) return;
      const prev = el.value;
      el.innerHTML = opts || '<option value="">（无模型）</option>';
      if (prev) el.value = prev;
    });
    const inv = $("#codexModelInventory");
    if (inv) {
      inv.textContent = state.models.length
        ? state.models.map((m) => m.id + ((m.context_window || m.context_length) ? "  # ctx " + (m.context_window || m.context_length) : "")).join("\n")
        : "（暂无模型，请先同步目录）";
    }
    const dl = $("#modelList");
    if (dl) {
      dl.innerHTML = state.models.map((m) => '<option value="' + escapeHTML(m.id) + '"></option>').join("");
    }
    renderTools();
  }

  function fmtNum(v) {
    const n = Number(v);
    return Number.isFinite(n) && n > 0 ? n.toLocaleString("en-US") : "--";
  }

  function renderModels() {
    const body = $("#modelRows");
    if (!state.models.length) {
      body.innerHTML = '<tr><td colspan="7" class="activity-empty">暂无模型，点击"从上游同步"</td></tr>';
      return;
    }
    body.innerHTML = state.models.map((m, idx) => {
      const caps = m.capabilities || {};
      const tags = [caps.image ? "图片" : "", caps.reasoning ? "深度思考" : "", caps.tools ? "工具" : ""]
        .filter(Boolean).join(" / ") || "--";
      return "<tr>" +
        '<td class="col-idx">' + (idx + 1) + "</td>" +
        '<td class="mono"><span class="model-id-cell"><span>' + escapeHTML(m.id) + '</span><button class="button button-ghost button-sm mini-copy" type="button" data-copy-text="' + escapeHTML(m.id) + '">复制</button></span></td>' +
        "<td>" + escapeHTML(m.display_name || m.name || "-") + "</td>" +
        "<td>" + fmtNum(m.context_window || m.context_length) + "</td>" +
        "<td>" + fmtNum(m.max_input_tokens) + "</td>" +
        "<td>" + fmtNum(m.max_output_tokens) + "</td>" +
        "<td>" + escapeHTML(tags) + "</td>" +
        "</tr>";
    }).join("");
  }

  async function loadModels() {
    try {
      // 走控制台专用的免鉴权入口：开了 api_key 后 /v1/models 会 401，
      // 接入管理页与模型管理页会整体空白（控制台请求不带 Authorization）。
      const r = await api("/console/api/models");
      state.models = (r && r.data) || [];
      renderModels();
      fillModelSelects();
    } catch (e) {
      $("#modelRows").innerHTML = '<tr><td colspan="7" class="activity-empty">加载失败：' + escapeHTML(e.message) + "</td></tr>";
    }
  }

  async function syncModels() {
    const btn = $("#refreshModels");
    const chip = $("#modelSyncChip");
    btn.disabled = true;
    chip.textContent = "同步中…";
    chip.className = "chip warn";
    try {
      await api("/console/api/models/refresh", { method: "POST" });
      await loadModels();
      chip.textContent = "已同步 " + new Date().toLocaleTimeString();
      chip.className = "chip ok";
      toast("模型目录已更新", "ok");
    } catch (e) {
      chip.textContent = "同步失败";
      chip.className = "chip bad";
      toast("同步失败：" + e.message, "bad");
    } finally {
      btn.disabled = false;
    }
  }

  function renderAliases() {
    const body = $("#aliasRows");
    const entries = Object.entries(state.aliases);
    body.innerHTML = entries.map(([k, v], idx) =>
      "<tr>" +
      '<td class="col-idx">' + (idx + 1) + "</td>" +
      '<td><input class="input mono" data-alias-key="' + idx + '" value="' + escapeHTML(k) + '"></td>' +
      '<td><input class="input mono" data-alias-val="' + idx + '" value="' + escapeHTML(v) + '" list="modelList"></td>' +
      '<td><button class="button button-danger" data-alias-del="' + idx + '" type="button">删除</button></td>' +
      "</tr>").join("") || '<tr><td colspan="4" class="activity-empty">暂无别名</td></tr>';
  }

  function collectAliases() {
    const out = {};
    $$("[data-alias-key]").forEach((input) => {
      const idx = input.dataset.aliasKey;
      const valEl = $('[data-alias-val="' + idx + '"]');
      const k = input.value.trim();
      const v = valEl ? valEl.value.trim() : "";
      if (k && v) out[k] = v;
    });
    return out;
  }

  async function loadAliases() {
    try {
      const r = await api("/console/api/aliases");
      // 新契约是 {aliases, supported}；`data` 分支只是兼容旧网关（滚动升级时前端可能先到）。
      state.aliases = (r && (r.aliases || r.data)) || {};
      state.supported = (r && r.supported) || [];
      renderAliases();
    } catch (e) {
      setText($("#aliasMessage"), "加载别名失败：" + e.message);
    }
  }

  async function saveAliases() {
    const msg = $("#aliasMessage");
    try {
      state.aliases = collectAliases();
      await api("/console/api/aliases", { method: "PUT", body: { aliases: state.aliases } });
      msg.textContent = "已保存 " + Object.keys(state.aliases).length + " 条别名";
      toast("别名已保存", "ok");
    } catch (e) {
      msg.textContent = "保存失败：" + e.message;
      toast("保存失败：" + e.message, "bad");
    }
  }

  ON_ENTER.models = () => { if (!state.models.length) loadModels(); loadAliases(); };

  function initModels() {
    $("#refreshModels").addEventListener("click", syncModels);
    $("#saveAliases").addEventListener("click", saveAliases);
    $("#addAlias").addEventListener("click", () => {
      state.aliases = collectAliases();
      const n = Object.keys(state.aliases).length;
      state.aliases["alias-" + (n + 1)] = state.models[0] ? state.models[0].id : "";
      renderAliases();
    });
    $("#aliasRows").addEventListener("click", (ev) => {
      const del = ev.target.closest("[data-alias-del]");
      if (!del) return;
      state.aliases = collectAliases();
      const entries = Object.entries(state.aliases);
      entries.splice(Number(del.dataset.aliasDel), 1);
      state.aliases = Object.fromEntries(entries);
      renderAliases();
    });
  }

  // ── 授权 ─────────────────────────────────────────────────
  let pollTimer = 0;
  // lastAuthState 记住最近一次登录的 state：粘贴回调地址时要带回去校验。
  let lastAuthState = "";

  async function login() {
    const msg = $("#authMessage");
    // 先开窗再请求，避免异步后被浏览器拦截（§16.3）
    const win = window.open("", "codefree2api-auth", "width=520,height=640,menubar=no,toolbar=no");
    msg.textContent = "正在请求授权地址…";
    try {
      const r = await api("/auth/codefree/start", { method: "POST" });
      const url = r && r.authorization_url;
      const st = r && r.state;
      if (!url) throw new Error("网关未返回授权地址");
      lastAuthState = st || "";
      if (win) win.location.assign(url);
      else { msg.textContent = "弹窗被拦截，已改为整页跳转…"; location.assign(url); return; }
      msg.textContent = "请在弹窗中完成登录，本页会自动检测…";
      pollAuthorization(st, win);
    } catch (e) {
      if (win) win.close();
      msg.textContent = "发起授权失败：" + e.message;
      toast("发起授权失败：" + e.message, "bad");
    }
  }

  // completeFromPaste 用粘贴回来的回调地址（或授权码）完成登录。
  //
  // 为什么需要这条路径：授权页不一定会把浏览器送回本机端口——有的只把
  // 回调 URL 显示在页面上，用户换浏览器/端口也不通。原版客户端同样支持粘贴回来。
  async function completeFromPaste() {
    const box = $("#authPasteInput");
    const input = (box && box.value || "").trim();
    if (!input) {
      toast("请先粘贴回调地址或授权码", "bad");
      return;
    }
    if (!lastAuthState) {
      toast("请先点「登录 CodeFree」发起一次授权", "bad");
      return;
    }
    const btn = $("#authPasteButton");
    btn.disabled = true;
    setText($("#authMessage"), "正在用粘贴的内容完成登录…");
    try {
      await api("/auth/codefree/complete", {
        method: "POST",
        body: { state: lastAuthState, input },
      });
      clearInterval(pollTimer);
      if (box) box.value = "";
      setText($("#authMessage"), "授权成功，正在刷新状态…");
      toast("授权成功", "ok");
      loadHealth();
    } catch (e) {
      setText($("#authMessage"), "完成登录失败：" + e.message);
      toast("完成登录失败：" + e.message, "bad");
    } finally {
      btn.disabled = false;
    }
  }

  function pollAuthorization(st, win) {
    clearInterval(pollTimer);
    let n = 0;
    pollTimer = setInterval(async () => {
      n++;
      if (n > 180) {
        clearInterval(pollTimer);
        setText($("#authMessage"), "等待超时（6 分钟）；若授权页已给出回调地址，可粘贴到上方输入框完成。");
        return;
      }
      try {
        const r = await api("/auth/codefree/status?state=" + encodeURIComponent(st));
        if (r && r.completed) {
          clearInterval(pollTimer);
          // 跨域导航后 win 引用会失效，按窗口名取回（§16.3 第 5 条）
          const w = window.open("", "codefree2api-auth");
          if (w) w.close();
          setText($("#authMessage"), "授权成功，正在刷新状态…");
          toast("授权成功", "ok");
          loadHealth();
        }
      } catch (e) {
        // 单次失败继续轮询
      }
    }, 2000);
  }

  async function logout() {
    if (!confirm("确定退出登录？将删除本机保存的授权文件。")) return;
    try {
      await api("/auth/codefree/logout", { method: "POST" });
      toast("已退出登录", "ok");
      setText($("#authMessage"), "已退出登录。");
      loadHealth();
    } catch (e) {
      toast("退出失败：" + e.message, "bad");
    }
  }

  ON_ENTER.auth = () => { loadHealth(); };

  function initAuth() {
    $("#loginButton").addEventListener("click", login);
    $("#logoutButton").addEventListener("click", logout);
    const pasteBtn = $("#authPasteButton");
    if (pasteBtn) pasteBtn.addEventListener("click", completeFromPaste);
  }

  // ── 多轮对话 ────────────────────────────────────────────
  function fileToDataURL(file) {
    return new Promise((resolve, reject) => {
      const fr = new FileReader();
      fr.onload = () => resolve(String(fr.result));
      fr.onerror = () => reject(fr.error);
      fr.readAsDataURL(file);
    });
  }

  function chatEls() {
    return {
      content: $("#chatContent"),
      rendered: $("#chatContentRendered"),
      reasoning: $("#chatReasoning"),
      tools: $("#chatToolsOutput"),
      usage: $("#chatUsage"),
      empty: $("#chatEmptyState"),
    };
  }

  async function sendChat(ev) {
    ev.preventDefault();
    const els = chatEls();
    const model = $("#chatModel").value;
    const user = $("#chatUser").value.trim();
    if (!model) return toast("请选择模型", "bad");
    if (!user) return toast("请输入内容", "bad");

    const messages = [];
    const sys = $("#chatSystem").value.trim();
    if (sys) messages.push({ role: "system", content: sys });

    let userContent = user;
    const file = $("#chatImage").files && $("#chatImage").files[0];
    try {
      if (file) {
        const dataURL = await fileToDataURL(file);
        userContent = [
          { type: "text", text: user },
          { type: "image_url", image_url: { url: dataURL } },
        ];
        showImagePreview("#chatImagePreview", dataURL);
      }
    } catch (e) {
      return toast("读取图片失败：" + e.message, "bad");
    }
    messages.push({ role: "user", content: userContent });

    const body = {
      model: model,
      messages: messages,
      temperature: Number($("#chatTemperature").value || 0.7),
      max_tokens: Number($("#chatMaxTokens").value || 1024),
      stream: $("#chatStream").checked,
    };
    const toolsRaw = $("#chatTools").value.trim();
    if (toolsRaw) {
      try { body.tools = JSON.parse(toolsRaw); }
      catch (e) { return toast("工具定义不是合法的 JSON 格式", "bad"); }
    }

    els.empty.hidden = true;
    els.content.textContent = "";
    els.reasoning.textContent = "";
    els.tools.textContent = "";
    els.usage.textContent = "";
    els.rendered.hidden = true;
    els.content.hidden = false;

    const started = performance.now();
    const elapsed = $("#chatElapsed");
    const send = $("#chatSend");
    const abort = $("#chatAbort");
    send.disabled = true;
    abort.disabled = false;
    state.chatAbort = new AbortController();

    const mdOn = () => $("#chatMarkdownToggle").checked;

    try {
      const res = await fetch("/console/api/chat/completions", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
        signal: state.chatAbort.signal,
      });
      if (!res.ok) {
        const t = await res.text();
        throw new Error("HTTP " + res.status + " " + t.slice(0, 300));
      }
      if (!body.stream) {
        const data = await res.json();
        const choice = (data.choices && data.choices[0]) || {};
        const msg = choice.message || {};
        els.content.textContent = msg.content || "";
        els.reasoning.textContent = msg.reasoning_content || "";
        els.tools.textContent = msg.tool_calls ? JSON.stringify(msg.tool_calls, null, 2) : "";
        els.usage.textContent = data.usage ? JSON.stringify(data.usage, null, 2) : "";
        if (mdOn() && msg.content) {
          els.rendered.innerHTML = renderMarkdown(msg.content);
          els.rendered.hidden = false;
          els.content.hidden = true;
        }
      } else {
        let text = "";
        let reasoning = "";
        const toolCalls = [];
        await readSSE(res, (ev) => {
          if (ev.data === "[DONE]") return;
          let chunk;
          try { chunk = JSON.parse(ev.data); } catch (e) { return; }
          if (chunk.usage) els.usage.textContent = JSON.stringify(chunk.usage, null, 2);
          // 上游中途失败时网关发的是 `{"error":{...}}` 帧（没有 choices）。这里不处理
          // 就会被 `!choices.length` 静默吞掉，页面停在半截正文，用户以为模型卡住。
          if (chunk.error) {
            const err = chunk.error;
            const detail = typeof err === "string" ? err : (err.message || JSON.stringify(err));
            text += (text ? "\n" : "") + "[上游错误] " + detail;
            els.content.textContent = text;
            return;
          }
          const choices = chunk.choices || [];
          if (!choices.length) return;
          const delta = choices[0].delta || {};
          if (typeof delta.content === "string" && delta.content) {
            text += delta.content;
            els.content.textContent = text;
          }
          // 仅消费 reasoning_content，忽略 reasoning/reason_content 别名（§5.1.1 N-01）
          if (typeof delta.reasoning_content === "string" && delta.reasoning_content) {
            reasoning += delta.reasoning_content;
            els.reasoning.textContent = reasoning;
          }
          if (Array.isArray(delta.tool_calls)) {
            delta.tool_calls.forEach((tc) => {
              const idx = tc.index != null ? tc.index : toolCalls.length;
              const slot = toolCalls[idx] || (toolCalls[idx] = { id: "", type: "function", function: { name: "", arguments: "" } });
              if (tc.id) slot.id = tc.id;
              if (tc.type) slot.type = tc.type;
              if (tc.function) {
                if (tc.function.name) slot.function.name = tc.function.name;
                if (tc.function.arguments) slot.function.arguments += tc.function.arguments;
              }
            });
            els.tools.textContent = JSON.stringify(toolCalls, null, 2);
          }
        });
        if (mdOn() && text) {
          els.rendered.innerHTML = renderMarkdown(text);
          els.rendered.hidden = false;
          els.content.hidden = true;
        }
      }
    } catch (e) {
      if (e.name === "AbortError") {
        els.content.textContent += "\n[已中止]";
        toast("已中止", null);
      } else {
        els.content.textContent = "请求失败：" + e.message;
        toast("请求失败：" + e.message, "bad");
      }
    } finally {
      send.disabled = false;
      abort.disabled = true;
      state.chatAbort = null;
      if (elapsed) elapsed.textContent = ((performance.now() - started) / 1000).toFixed(2) + "s";
      syncPanelBadges("chatOutputPanel", {
        reasoning: !!els.reasoning.textContent.trim(),
        tools: !!els.tools.textContent.trim(),
      });
    }
  }

  function showImagePreview(sel, dataURL) {
    const box = $(sel);
    if (!box) return;
    box.hidden = false;
    box.innerHTML = '<span class="section-label">已附加图片</span>';
    const img = document.createElement("img");
    img.src = dataURL;
    img.alt = "已附加图片";
    img.style.maxWidth = "220px";
    img.style.borderRadius = "8px";
    box.appendChild(img);
  }

  ON_ENTER.chat = () => { if (!state.models.length) loadModels(); };

  function syncPanelBadges(panelID, checks) {
    const panel = document.getElementById(panelID);
    if (!panel) return;
    Object.keys(checks).forEach((name) => {
      const tab = panel.querySelector('.tab[data-tab="' + name + '"]');
      if (tab) tab.classList.toggle("has-data", !!checks[name]);
    });
  }

  function bindSubmitShortcut(inputID, formID) {
    const el = document.getElementById(inputID);
    const form = document.getElementById(formID);
    if (!el || !form) return;
    el.addEventListener("keydown", (ev) => {
      if ((ev.metaKey || ev.ctrlKey) && ev.key === "Enter") {
        ev.preventDefault();
        if (typeof form.requestSubmit === "function") form.requestSubmit();
        else form.dispatchEvent(new Event("submit", { cancelable: true, bubbles: true }));
      }
    });
  }

  function initChat() {
    $("#chatForm").addEventListener("submit", sendChat);
    bindSubmitShortcut("chatUser", "chatForm");
    $("#chatCopyOutput").addEventListener("click", () => copyText($("#chatContent").textContent || ""));
    $("#chatClearOutput").addEventListener("click", () => {
      const els = chatEls();
      els.content.textContent = "";
      els.rendered.innerHTML = "";
      els.rendered.hidden = true;
      els.content.hidden = false;
      els.reasoning.textContent = "";
      els.tools.textContent = "";
      els.usage.textContent = "";
      els.empty.hidden = false;
      setText($("#chatElapsed"), "");
      syncPanelBadges("chatOutputPanel", { reasoning: false, tools: false });
    });
    $("#chatAbort").addEventListener("click", () => { if (state.chatAbort) state.chatAbort.abort(); });
    $("#chatMarkdownToggle").addEventListener("change", (ev) => {
      const els = chatEls();
      const has = !!els.content.textContent;
      els.rendered.hidden = !(ev.target.checked && has);
      els.content.hidden = ev.target.checked && has;
      if (ev.target.checked && has) els.rendered.innerHTML = renderMarkdown(els.content.textContent);
    });
    $("#chatExampleBtn").addEventListener("click", () => {
      $("#chatUser").value = "用三句话解释什么是 OpenAI 兼容网关。";
      $("#chatSystem").value = "你是简洁的技术助手，用中文回答。";
    });
  }

  // ── 任务调用 ────────────────────────────────────────────
  async function sendResponse(ev) {
    ev.preventDefault();
    const model = $("#responseModel").value;
    const input = $("#responseInput").value.trim();
    if (!model) return toast("请选择模型", "bad");
    if (!input) return toast("请输入内容", "bad");

    let payloadInput = input;
    const file = $("#responseImage").files && $("#responseImage").files[0];
    if (file) {
      try {
        const dataURL = await fileToDataURL(file);
        payloadInput = [{
          role: "user",
          content: [
            { type: "input_text", text: input },
            { type: "input_image", image_url: dataURL, detail: "high" },
          ],
        }];
        showImagePreview("#responseImagePreview", dataURL);
      } catch (e) {
        return toast("读取图片失败：" + e.message, "bad");
      }
    }

    const body = {
      model: model,
      input: payloadInput,
      store: $("#responseStore").checked,
      stream: $("#responseStream").checked,
    };
    const instr = $("#responseInstructions").value.trim();
    if (instr) body.instructions = instr;
    const prev = $("#previousResponse").value.trim();
    if (prev) body.previous_response_id = prev;
    const effort = $("#responseEffort").value;
    if (effort) body.reasoning = { effort: effort };
    const toolsRaw = $("#responseTools").value.trim();
    if (toolsRaw) {
      try { body.tools = JSON.parse(toolsRaw); }
      catch (e) { return toast("工具定义不是合法 JSON", "bad"); }
    }

    const els = {
      content: $("#responseContent"),
      rendered: $("#responseContentRendered"),
      usage: $("#responseUsage"),
      tools: $("#responseToolsOutput"),
      events: $("#responseEvents"),
      empty: $("#responseEmptyState"),
    };
    els.empty.hidden = true;
    els.content.textContent = "";
    els.usage.textContent = "";
    els.tools.textContent = "";
    els.events.textContent = "";
    els.rendered.hidden = true;
    els.content.hidden = false;
    setText($("#responseID"), "--");

    const started = performance.now();
    const send = $("#responseSend");
    const abort = $("#responseAbort");
    send.disabled = true;
    abort.disabled = false;
    state.respAbort = new AbortController();
    let seq = 0;
    const mdOn = () => $("#responseMarkdownToggle").checked;

    try {
      const res = await fetch("/console/api/responses", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
        signal: state.respAbort.signal,
      });
      if (!res.ok) {
        const t = await res.text();
        throw new Error("HTTP " + res.status + " " + t.slice(0, 300));
      }
      if (!body.stream) {
        const data = await res.json();
        applyResponseObject(data, els, mdOn);
      } else {
        let text = "";
        await readSSE(res, (ev) => {
          seq++;
          els.events.textContent += "#" + seq + " " + ev.event + "\n";
          if (els.events.textContent.length > 5000) {
            els.events.textContent = els.events.textContent.slice(-5000);
          }
          let data;
          try { data = JSON.parse(ev.data); } catch (e) { return; }
          if (ev.event === "response.created" && data.response && data.response.id) {
            setText($("#responseID"), data.response.id);
          } else if (ev.event === "response.output_text.delta" && typeof data.delta === "string") {
            text += data.delta;
            els.content.textContent = text;
          } else if (ev.event === "response.completed" && data.response) {
            applyResponseObject(data.response, els, mdOn);
          } else if (ev.event === "response.failed" || ev.event === "error") {
            els.content.textContent += "\n[上游返回错误] " + JSON.stringify(data).slice(0, 400);
          }
        });
        if (mdOn() && text && !els.rendered.innerHTML) {
          els.rendered.innerHTML = renderMarkdown(text);
          els.rendered.hidden = false;
          els.content.hidden = true;
        }
      }
    } catch (e) {
      if (e.name === "AbortError") {
        els.content.textContent += "\n[已中止]";
      } else {
        els.content.textContent = "请求失败：" + e.message;
        toast("请求失败：" + e.message, "bad");
      }
    } finally {
      send.disabled = false;
      abort.disabled = true;
      state.respAbort = null;
      setText($("#responseElapsed"), ((performance.now() - started) / 1000).toFixed(2) + "s");
      syncPanelBadges("responseOutputPanel", {
        tools: !!els.tools.textContent.trim(),
      });
    }
  }

  function applyResponseObject(data, els, mdOn) {
    if (!data) return;
    if (data.id) { setText($("#responseID"), data.id); const cp = $("#responseCopyID"); if (cp) cp.hidden = false; }
    let text = data.output_text;
    if (!text && Array.isArray(data.output)) {
      const parts = [];
      data.output.forEach((item) => {
        if (item.type === "message" && Array.isArray(item.content)) {
          item.content.forEach((c) => {
            if (c.type === "output_text" && c.text) parts.push(c.text);
          });
        }
      });
      text = parts.join("\n");
    }
    if (!text) {
      const out = [];
      (data.output || []).forEach((item) => {
        if (item.type === "function_call") out.push(item);
      });
      if (out.length) els.tools.textContent = JSON.stringify(out, null, 2);
    }
    els.content.textContent = text || "";
    if (mdOn && mdOn() && text) {
      els.rendered.innerHTML = renderMarkdown(text);
      els.rendered.hidden = false;
      els.content.hidden = true;
    }
    els.usage.textContent = data.usage ? JSON.stringify(data.usage, null, 2) : "";
    const calls = (data.output || []).filter((x) => x.type === "function_call");
    if (calls.length) els.tools.textContent = JSON.stringify(calls, null, 2);
  }

  ON_ENTER.responses = () => { if (!state.models.length) loadModels(); };

  function initResponses() {
    $("#responsesForm").addEventListener("submit", sendResponse);
    bindSubmitShortcut("responseInput", "responsesForm");
    $("#responseCopyOutput").addEventListener("click", () => copyText($("#responseContent").textContent || ""));
    $("#responseClearOutput").addEventListener("click", () => {
      const els = respEls();
      els.content.textContent = "";
      els.rendered.innerHTML = "";
      els.rendered.hidden = true;
      els.content.hidden = false;
      els.tools.textContent = "";
      els.usage.textContent = "";
      els.events.textContent = "";
      els.empty.hidden = false;
      setText($("#responseElapsed"), "");
      setText($("#responseID"), "--");
      $("#responseCopyID").hidden = true;
      syncPanelBadges("responseOutputPanel", { tools: false });
    });
    $("#responseAbort").addEventListener("click", () => { if (state.respAbort) state.respAbort.abort(); });
    $("#responseExampleBtn").addEventListener("click", () => {
      $("#responseInput").value = "用一句话说明 Responses API 与 Chat Completions 的区别。";
      $("#responseInstructions").value = "用中文回答，不超过 40 字。";
    });
    $("#responseCopyID").addEventListener("click", () => copyText($("#responseID").textContent || ""));
  }

  // ── 接入管理 ─────────────────────────────────────────────
  function currentModel() {
    const sel = $("#integrationModel");
    const v = sel && sel.value;
    return v || (state.models[0] && state.models[0].id) || "your-model";
  }

  function renderTools() {
    if (!$("#curlManual")) return;
    const base = origin();
    const model = currentModel();
    // 多模态：只有当前选中的模型声明 image 才追加图片输入的示例，
    // 否则纯文本模型看到 image_url 示例会以为网关支持而反复踩 400。
    const selected = state.models.find((m) => (m.id || m.name) === model);
    const supportsImage = Boolean(selected && selected.capabilities && selected.capabilities.image);
    const curlLines = [
      "curl " + base + "/v1/chat/completions \\",
      '  -H "Content-Type: application/json" \\',
      '  -H "Authorization: Bearer local" \\',
      "  -d '{\"model\":\"" + model + "\",\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}]}'",
      "",
      "# 流式",
      "curl -N " + base + "/v1/chat/completions \\",
      '  -H "Content-Type: application/json" \\',
      "  -d '{\"model\":\"" + model + "\",\"stream\":true,\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}]}'",
    ];
    if (supportsImage) {
      curlLines.push(
        "",
        "# 图片输入（" + model + " 是多模态模型）",
        "curl " + base + "/v1/chat/completions \\",
        '  -H "Content-Type: application/json" \\',
        "  -d '{\"model\":\"" + model + "\",\"messages\":[{\"role\":\"user\",\"content\":[{\"type\":\"text\",\"text\":\"这张图里有什么？\"},{\"type\":\"image_url\",\"image_url\":{\"url\":\"data:image/png;base64,<...>\"}}]}]}'",
      );
    }
    $("#curlManual").textContent = curlLines.join("\n");

    $("#codexManual").textContent = [
      "# ~/.codex/config.toml",
      'model = "' + model + '"',
      'model_provider = "codefree2api"',
      "",
      "[model_providers.codefree2api]",
      'name = "CodeFree 2API"',
      'base_url = "' + base + '/v1"',
      'env_key = "CODEFREE2API_KEY"',
      'wire_api = "responses"',
      "",
      "# 环境变量",
      "CODEFREE2API_KEY=local",
    ].join("\n");

    $("#claudeManual").textContent = [
      "# macOS / Linux",
      "export ANTHROPIC_BASE_URL=" + base,
      "export ANTHROPIC_AUTH_TOKEN=local",
      "",
      "# 或写入 ~/.claude/settings.json",
      JSON.stringify({
        env: { ANTHROPIC_BASE_URL: base, ANTHROPIC_AUTH_TOKEN: "local" },
      }, null, 2),
    ].join("\n");

    $("#omoManual").textContent = [
      "# OmO（OpenAI 兼容配置）",
      "OPENAI_BASE_URL=" + base + "/v1",
      "OPENAI_API_KEY=local",
      "",
      "# 校验",
      'curl -s "' + base + '/v1/models" | head -c 200',
    ].join("\n");

    const sdkLines = [
      "from openai import OpenAI",
      "",
      "client = OpenAI(base_url=\"" + base + "/v1\", api_key=\"local\")",
      "resp = client.chat.completions.create(",
      "    model=\"" + model + "\",",
      "    messages=[{\"role\": \"user\", \"content\": \"hi\"}],",
      ")",
      "print(resp.choices[0].message.content)",
    ];
    if (supportsImage) {
      sdkLines.push(
        "",
        "# 图片输入：content 传数组（base64 或 http URL 均可）",
        "resp = client.chat.completions.create(",
        "    model=\"" + model + "\",",
        "    messages=[{\"role\": \"user\", \"content\": [",
        "        {\"type\": \"text\", \"text\": \"这张图里有什么？\"},",
        "        {\"type\": \"image_url\", \"image_url\": {\"url\": \"data:image/png;base64,<...>\"}},",
        "    ]}],",
        ")",
      );
    }
    $("#sdkManual").textContent = sdkLines.join("\n");

    const winCmd = "powershell -ExecutionPolicy Bypass -File .\\setup.ps1 -Action 1 -BaseUrl " + base;
    const unixCmd = "bash ./setup.sh --action 1 --base-url " + base;
    $("#windowsSetupCommand").value = winCmd;
    $("#unixSetupCommand").value = unixCmd;
  }

  ON_ENTER.tools = () => { if (!state.models.length) loadModels(); else renderTools(); };

  function initTools() {
    $$("[data-tool]").forEach((tab) => {
      tab.addEventListener("click", () => {
        $$("[data-tool]").forEach((t) => t.classList.toggle("is-active", t === tab));
        ["curl", "codex", "claude", "omo", "sdk"].forEach((name) => {
          const panel = $("#tool-" + name);
          if (panel) panel.classList.toggle("is-active", name === tab.dataset.tool);
        });
      });
    });
    const sel = $("#integrationModel");
    if (sel) sel.addEventListener("change", renderTools);
    document.addEventListener("click", (ev) => {
      const pre = ev.target.closest(".code-block");
      if (pre && ev.detail === 2) copyText(pre.textContent || "");
    });
  }

  // ── 设置（桌面端端口）──────────────────────────────────
  // 后端 GET/PUT /console/api/settings；非桌面形态 configurable=false，
  // 页面只显示一句"这里不接管"，不假装能保存。
  function applySettingsView(data) {
    const form = $("#settingsForm");
    const unsupported = $("#settingsUnsupported");
    if (!form || !unsupported) return;
    if (!data.configurable) {
      form.hidden = true;
      unsupported.hidden = false;
      return;
    }
    form.hidden = false;
    unsupported.hidden = true;
    const auto = data.port_mode === "auto";
    const autoInput = $("#portModeAuto");
    const fixedInput = $("#portModeFixed");
    if (autoInput) autoInput.checked = auto;
    if (fixedInput) fixedInput.checked = !auto;
    const portInput = $("#portValue");
    if (portInput) {
      portInput.value = data.port;
      portInput.disabled = auto;
    }
    // 当前运行端口以服务端的 listen_addr 为准：自动端口模式下配置里是 127.0.0.1:0，
    // 页面从 location.port 推不出真实端口（反向代理、换 host 时更会偏）。
    const addr = String(data.listen_addr || "").trim();
    setText($("#settingsLiveAddr"), addr || "未知");
    const via = location.port || "80";
    const hint = addr && addr.endsWith(":" + via)
      ? "本页就从这个端口访问 · 默认 " + data.default_port
      : "本页经 " + via + " 访问 · 默认 " + data.default_port;
    setText($("#settingsLiveHint"), hint);
    if (data.version) {
      setText($("#appVersion"), data.version);
      setText($("#aboutVersionBadge"), data.version);
      setText($("#aboutVersion"), data.version);
    }
    setText($("#aboutPlatform"), data.platform || "--");
    setText($("#aboutBuildTime"), data.build_time && data.build_time !== "unknown" ? fmtTime(data.build_time) : "--");
    setText($("#aboutListenAddr"), addr || "--");
    updatePortPreview();
  }

  function updatePortPreview() {
    const el = $("#portPreview");
    if (!el) return;
    const auto = $("#portModeAuto") && $("#portModeAuto").checked;
    if (auto) {
      el.textContent = "保存后将自动挑选空闲端口并跳转到新地址";
      return;
    }
    const val = Number($("#portValue") && $("#portValue").value);
    if (Number.isInteger(val) && val >= 1024 && val <= 65535) {
      el.textContent = "目标地址：" + location.protocol + "//" + location.hostname + ":" + val + "/console/";
    } else {
      el.textContent = "请输入 1024–65535 之间的端口";
    }
  }

  async function loadSettingsView() {
    try {
      const res = await fetch("/console/api/settings", { headers: { Accept: "application/json" } });
      if (!res.ok) throw new Error("HTTP " + res.status);
      applySettingsView(await res.json());
    } catch (err) {
      toast("读取设置失败：" + err.message, "bad");
    }
  }

  async function saveSettings() {
    const saveBtn = $("#settingsSave");
    const auto = $("#portModeAuto") && $("#portModeAuto").checked;
    const port = Number($("#portValue") && $("#portValue").value);
    if (!auto && (!Number.isInteger(port) || port < 1024 || port > 65535)) {
      toast("端口要在 1024–65535 之间；不确定就选「自动」", "bad");
      return;
    }
    const body = { port_mode: auto ? "auto" : "fixed", port: Number.isInteger(port) ? port : 0 };
    const origLabel = saveBtn ? saveBtn.textContent : "保存";
    if (saveBtn) {
      saveBtn.disabled = true;
      saveBtn.textContent = "保存中…";
    }
    try {
      const res = await fetch("/console/api/settings", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        toast((data.error && data.error.message) || "保存失败（HTTP " + res.status + "）", "bad");
        return;
      }
      applySettingsView(data);
      if (data.switched && data.listen_addr) {
        const m = String(data.listen_addr).match(/:(\d+)$/);
        const newPort = m ? m[1] : "";
        if (newPort && newPort !== (location.port || "80")) {
          const nextOrigin = location.protocol + "//" + location.hostname + ":" + newPort;
          const nextURL = nextOrigin + "/console/?switched=" + encodeURIComponent(newPort) + "#settings";
          toast("正在切换到端口 " + newPort + "…", "ok");
          const startedAt = Date.now();
          for (let i = 0; i < 25; i++) {
            await new Promise((r) => setTimeout(r, 200));
            try {
              await fetch(nextOrigin + "/healthz", { mode: "no-cors", cache: "no-store" });
              break;
            } catch (_) {
              // 新端口正在就绪，继续等待
            }
          }
          const elapsed = Date.now() - startedAt;
          if (elapsed < 500) {
            await new Promise((r) => setTimeout(r, 500 - elapsed));
          }
          if (typeof window.__cfNavigate === "function") window.__cfNavigate(nextURL);
          else location.replace(nextURL);
          return;
        }
        toast("设置已保存", "ok");
      } else if (data.restart_required) {
        toast("已保存，重启程序后生效", "ok");
      } else {
        toast("设置已保存", "ok");
      }
    } catch (err) {
      toast("保存失败：" + err.message, "bad");
    } finally {
      if (saveBtn) {
        saveBtn.disabled = false;
        saveBtn.textContent = origLabel;
      }
    }
  }

  function initSettings() {
    ON_ENTER.settings = loadSettingsView;
    ON_ENTER.about = loadSettingsView;
    const save = $("#settingsSave");
    if (save) save.addEventListener("click", saveSettings);
    // 联动挂在表单上做委托：单选按钮的 change 一定冒泡到 form，单个 input 绑不上时
    // 也不会出现"点了没反应"（之前逐元素绑定时有过这个症状）。
    const form = $("#settingsForm");
    if (form) {
      form.addEventListener("change", (ev) => {
        const t = ev.target;
        if (!t || t.name !== "portMode") return;
        const portInput = $("#portValue");
        if (portInput) portInput.disabled = $("#portModeAuto") ? $("#portModeAuto").checked : false;
        updatePortPreview();
      });
      const portInput = $("#portValue");
      if (portInput) portInput.addEventListener("input", updatePortPreview);
    }
  }

  // ── 输出面板 Tab ────────────────────────────────────────
  const TAB_PANELS = {
    "chatOutputPanel": {
      content: "chatContentBlock",
      reasoning: "chatReasoningBlock",
      tools: "chatToolsBlock",
      usage: "chatUsageBlock",
    },
    "responseOutputPanel": {
      content: "responseContentBlock",
      tools: "responseToolsOutputBlock",
      usage: "responseUsageBlock",
      events: "responseEventsBlock",
    },
  };

  function initTabs() {
    Object.keys(TAB_PANELS).forEach((panelID) => {
      const panel = document.getElementById(panelID);
      if (!panel) return;
      const bar = panel.querySelector(".tabs");
      if (!bar) return;
      const map = TAB_PANELS[panelID];
      bar.addEventListener("click", (ev) => {
        const tab = ev.target.closest(".tab");
        if (!tab || !tab.dataset.tab) return;
        const target = map[tab.dataset.tab];
        if (!target) return;
        Array.from(bar.querySelectorAll(".tab")).forEach((t) => t.classList.toggle("is-active", t === tab));
        Object.keys(map).forEach((name) => {
          const el = document.getElementById(map[name]);
          if (el) el.classList.toggle("is-active", map[name] === target);
        });
      });
    });
  }

  // ── 启动 ─────────────────────────────────────────────────
  function boot() {
    initTheme();
    initRouter();
    initHistory();
    initModels();
    initAuth();
    initChat();
    initResponses();
    initTools();
    initSettings();
    initTabs();

    document.addEventListener("click", (ev) => {
      const btn = ev.target.closest("[data-copy]");
      if (btn) {
        const target = document.getElementById(btn.dataset.copy);
        if (target) copyText(("value" in target ? target.value : target.textContent) || "");
        return;
      }
      const txtBtn = ev.target.closest("[data-copy-text]");
      if (txtBtn) copyText(txtBtn.dataset.copyText || "");
    });

    // 初始视图：hash 优先；/auth/codefree 回落 auth（§16.1）
    let initial = location.hash.slice(1);
    if (!initial && /\/auth\/codefree/.test(location.pathname)) initial = "auth";
    switchView(initial || "overview");

    loadHealth();
    setInterval(loadHealth, 10000);
    loadModels();
    fetch("/console/api/settings", { headers: { Accept: "application/json" } })
      .then((r) => (r && r.ok ? r.json() : null))
      .then((d) => { if (d) applySettingsView(d); })
      .catch(() => {});

    const switchedPort = new URLSearchParams(location.search).get("switched");
    if (switchedPort) {
      toast("已切换到新端口 " + switchedPort, "ok");
      if (history && history.replaceState) {
        history.replaceState(null, "", location.pathname + location.hash);
      }
    }
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", boot);
  } else {
    boot();
  }
})();
