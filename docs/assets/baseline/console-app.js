(() => {
  "use strict";

  const $ = (selector, root = document) => root.querySelector(selector);
  const $$ = (selector, root = document) => Array.from(root.querySelectorAll(selector));
  const state = {
    models: [],
    aliases: [],
    aliasSupported: [],
    health: null,
    healthPollTimer: null,
    healthPollAttempts: 0,
    overviewChartTimer: null,
    historyCursor: 0,
    historyLoading: false,
    chatController: null,
    responseController: null,
    chatMarkdown: true,
    responseMarkdown: true,
    responseID: "",
    integrationTab: "codex",
  };

  const viewNames = {
    overview: "概览",
    auth: "CodeFree 授权",
    models: "模型目录",
    chat: "Chat 测试",
    responses: "Responses 测试",
    tools: "接入工具",
    history: "响应历史",
  };
  const viewGroups = {
    overview: "监控",
    history: "监控",
    chat: "测试",
    responses: "测试",
    auth: "配置",
    models: "配置",
    tools: "配置",
  };

  async function apiFetch(path, options = {}) {
    const headers = new Headers(options.headers || {});
    if (!headers.has("Accept")) headers.set("Accept", "application/json");
    if (!headers.has("Content-Type")) headers.set("Content-Type", "application/json");
    return fetch(path, { ...options, headers });
  }

  async function readJSONResponse(response) {
    const text = await response.text();
    let payload = null;
    try {
      payload = text ? JSON.parse(text) : null;
    } catch {
      throw new Error(text || `HTTP ${response.status}`);
    }
    if (!response.ok) {
      const message = payload?.error?.message || payload?.message || text || `HTTP ${response.status}`;
      throw new Error(message);
    }
    return payload;
  }

  function switchView(view, push = true) {
    if (!viewNames[view]) view = "overview";
    $$(".view").forEach((node) => node.classList.toggle("is-active", node.id === `view-${view}`));
    $$(".nav-item").forEach((node) => node.classList.toggle("is-active", node.dataset.view === view));
    $("#sidebar").classList.remove("is-open");
    document.title = `${viewNames[view]} · CodeFree 2API`;
    $("#viewTitle").textContent = viewNames[view];
    $("#viewCrumb").textContent = viewGroups[view];
    if (push && location.hash !== `#${view}`) history.replaceState(null, "", `#${view}`);
    refreshVisibleView();
  }

  function refreshVisibleView() {
    const active = $(".view.is-active")?.id?.replace("view-", "") || "overview";
    if (active === "overview" || active === "auth") loadHealth();
    if (active === "overview") {
      loadRecentActivity();
      loadModelUsage();
      loadRequestHistory();
    }
    // Keep the request-history chart live while the overview stays open, so
    // new requests show up without switching views.
    if (active === "overview" && !state.overviewChartTimer) {
      state.overviewChartTimer = setInterval(() => {
        if ($(".view.is-active")?.id !== "view-overview") return;
        loadRequestHistory();
      }, 30000);
    }
    if (active !== "overview" && state.overviewChartTimer) {
      clearInterval(state.overviewChartTimer);
      state.overviewChartTimer = null;
    }
    if (active === "models") {
      loadModels(false);
      loadAliases();
    }
    if (active === "chat" || active === "responses") {
      ensureModels();
      requestAnimationFrame(syncTestHeights);
    }
    if (active === "tools") ensureModels();
    if (active === "history") loadHistory(true);
  }

  const testHeightGroups = [
    { form: "#chatForm", panel: "#chatOutputPanel", scroll: "#chatOutputScroll" },
    { form: "#responsesForm", panel: "#responseOutputPanel", scroll: "#responseOutputScroll" },
  ];
  function syncTestHeights() {
    for (const group of testHeightGroups) {
      const form = $(group.form);
      const panel = $(group.panel);
      const scroll = $(group.scroll);
      if (!form || !panel || !scroll) continue;
      if (form.offsetParent === null) continue; // view hidden
      const formH = form.getBoundingClientRect().height;
      if (!formH) continue;
      const panelStyle = getComputedStyle(panel);
      const fixed = Array.from(panel.children)
        .filter((el) => el !== scroll)
        .reduce((sum, el) => sum + el.getBoundingClientRect().height, 0);
      const pad = parseFloat(panelStyle.paddingTop || 0) + parseFloat(panelStyle.paddingBottom || 0);
      const border = parseFloat(panelStyle.borderTopWidth || 0) + parseFloat(panelStyle.borderBottomWidth || 0);
      const bodyH = Math.max(0, formH - fixed - pad - border);
      scroll.style.height = bodyH + "px";
      scroll.style.maxHeight = bodyH + "px";
    }
  }
  window.addEventListener("resize", syncTestHeights);

  $$(".nav-item").forEach((button) => {
    button.addEventListener("click", () => switchView(button.dataset.view));
  });
  $$("[data-go]").forEach((button) => {
    button.addEventListener("click", () => switchView(button.dataset.go));
  });
  $("#menuButton").addEventListener("click", () => $("#sidebar").classList.toggle("is-open"));

  const themeToggle = $("#themeToggle");

  function readThemeCookie() {
    const match = document.cookie.match(/(?:^|;\s*)console-theme=(light|dark)(?:;|$)/);
    return match ? match[1] : "";
  }

  const ICON_MOON = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8Z"/></svg>';
  const ICON_SUN = '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="4.5"/><path d="M12 2v2.5M12 19.5V22M4.9 4.9l1.8 1.8M17.3 17.3l1.8 1.8M2 12h2.5M19.5 12H22M4.9 19.1l1.8-1.8M17.3 6.7l1.8-1.8"/></svg>';

  function applyTheme(dark) {
    document.body.classList.toggle("theme-dark", dark);
    themeToggle.innerHTML = (dark ? ICON_SUN : ICON_MOON) + `<span>${dark ? "浅色" : "暗色"}</span>`;
  }

  applyTheme(readThemeCookie() === "dark");
  themeToggle.addEventListener("click", () => {
    const dark = !document.body.classList.contains("theme-dark");
    document.cookie = `console-theme=${dark ? "dark" : "light"};max-age=31536000;path=/;samesite=strict`;
    applyTheme(dark);
  });
  window.addEventListener("hashchange", () => {
    const hash = location.hash.slice(1);
    if (hash) switchView(hash, false);
  });

  function statusLabel(value) {
    const labels = {
      valid: "有效",
      missing: "未授权",
      invalid: "授权无效",
      expired: "已过期",
      refresh_expired: "刷新令牌已过期",
      environment: "环境变量",
      oauth: "OAuth",
    };
    return labels[value] || value || "--";
  }

  function formatDate(value) {
    if (!value) return "--";
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return String(value);
    const pad = (n) => String(n).padStart(2, "0");
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
  }

  function formatDuration(value) {
    if (!value) return "--";
    let seconds = Number(value);
    if (!Number.isFinite(seconds)) {
      const raw = String(value).trim();
      const hours = raw.match(/([\d.]+)h/);
      const minutes = raw.match(/([\d.]+)m/);
      const secs = raw.match(/([\d.]+)s/);
      seconds = (hours ? Number(hours[1]) * 3600 : 0) +
        (minutes ? Number(minutes[1]) * 60 : 0) +
        (secs ? Number(secs[1]) : 0);
    }
    if (!Number.isFinite(seconds) || seconds <= 0) return String(value);
    if (seconds >= 86400) return `${(seconds / 86400).toFixed(seconds % 86400 ? 1 : 0)} 天`;
    if (seconds >= 3600) return `${(seconds / 3600).toFixed(seconds % 3600 ? 1 : 0)} 小时`;
    if (seconds >= 60) return `${(seconds / 60).toFixed(seconds % 60 ? 1 : 0)} 分钟`;
    return `${seconds} 秒`;
  }

  async function loadHealth() {
    const indicator = $("#liveIndicator");
    try {
      const response = await fetch("/healthz", { headers: { Accept: "application/json" } });
      const text = await response.text();
      let payload;
      try {
        payload = JSON.parse(text);
      } catch {
        throw new Error(text || `HTTP ${response.status}`);
      }
      state.health = payload;
      const healthy = response.ok;
      indicator.className = `live-indicator ${healthy ? "is-online" : "is-offline"}`;
      $("span", indicator).textContent = `${healthy ? "已连接" : "连接异常"} · ${location.host}`;
      $("#healthTitle").textContent = healthy ? "运行正常" : "需要处理";
      const chip = $("#healthChip");
      chip.className = `chip ${healthy ? "ok" : "err"}`;
      chip.textContent = healthy ? "健康" : "需处理";
      $("#databaseStatus").textContent = payload.database === "ok" ? "正常" : "异常";
      $("#authMode").textContent = statusLabel(payload.auth_mode);
      $("#authStatus").textContent = statusLabel(payload.auth_status);
      $("#authExpiry").textContent = formatDate(payload.auth_expires_at);
      $("#healthNote").textContent = healthy
        ? "数据库与授权均可用；授权完成后无需重启服务。"
        : payload.auth_status === "missing"
          ? "控制台可正常打开。前往授权页登录 CodeFree 后即可调用 API。"
          : "服务当前不可用，请检查数据库和 CodeFree 授权状态。";
      $("#concurrencyActive").textContent = payload.concurrency?.active ?? "--";
      $("#concurrencyLimit").textContent = `/ 上限 ${payload.concurrency?.limit ?? "--"}`;
      $("#retentionValue").textContent = formatDuration(payload.response_retention);
      renderAuth(payload);
      renderIntegration();
      scheduleHealthPoll(payload);
    } catch (error) {
      indicator.className = "live-indicator is-offline";
      $("span", indicator).textContent = "无法连接";
      $("#healthTitle").textContent = "连接失败";
      const chip = $("#healthChip");
      chip.className = "chip err";
      chip.textContent = "离线";
      $("#healthNote").textContent = error.message;
    }
  }

  async function loadRequestHistory() {
    const bars = $("#concurrencyBars");
    const axis = $("#concurrencyAxis");
    const note = $("#concurrencyPeak");
    if (!bars || !axis || !note) return;
    try {
      const response = await apiFetch("/console/api/request-history");
      const payload = await readJSONResponse(response);
      const data = Array.isArray(payload.data) ? payload.data : [];
      bars.replaceChildren();
      axis.replaceChildren();
      if (!data.length) {
        note.textContent = "近 1 小时无请求";
        return;
      }
      const counts = data.map((item) => item.count || 0);
      const max = Math.max(...counts);
      let peakIndex = counts.indexOf(max);
      data.forEach((item, index) => {
        const bar = document.createElement("i");
        const count = item.count || 0;
        bar.style.height = `${max > 0 ? Math.max((count / max) * 100, 3) : 3}%`;
        if (index === peakIndex && max > 0) bar.classList.add("hi");
        bars.append(bar);
        const label = document.createElement("span");
        label.textContent = index % 2 === 0 ? formatClock(item.bucket * 1000) : "";
        axis.append(label);
      });
      if (max > 0) {
        const peak = data[peakIndex];
        note.textContent = `近 1 小时峰值 ${max} 次/5min · 出现在 ${formatClock(peak.bucket * 1000)}`;
      } else {
        note.textContent = "近 1 小时无请求";
      }
    } catch (error) {
      note.textContent = error.message;
    }
  }

  function formatClock(timestamp) {
    const date = new Date(timestamp);
    return `${String(date.getHours()).padStart(2, "0")}:${String(date.getMinutes()).padStart(2, "0")}`;
  }

  async function loadModelUsage() {
    const wrap = $("#modelUsage");
    if (!wrap) return;
    try {
      const response = await apiFetch("/console/api/model-usage");
      const payload = await readJSONResponse(response);
      const data = Array.isArray(payload.data) ? payload.data : [];
      wrap.replaceChildren();
      if (!data.length) {
        wrap.append(Object.assign(document.createElement("div"), { className: "activity-empty", textContent: "暂无调用" }));
        return;
      }
      const max = Math.max(...data.map((item) => item.count), 1);
      for (const item of data) {
        const row = document.createElement("div");
        row.className = "usage-row";
        const label = document.createElement("span");
        label.className = "mono";
        label.title = item.model || "--";
        label.textContent = item.model || "--";
        const track = document.createElement("div");
        track.className = "bar-track";
        const fill = document.createElement("i");
        fill.className = "bar-fill";
        fill.style.width = `${Math.max((item.count / max) * 100, 1)}%`;
        track.append(fill);
        const count = document.createElement("span");
        count.className = "usage-count";
        count.textContent = String(item.count);
        row.append(label, track, count);
        wrap.append(row);
      }
    } catch (error) {
      wrap.replaceChildren(Object.assign(document.createElement("div"), { className: "activity-empty", textContent: error.message }));
    }
  }

  async function loadRecentActivity() {
    const wrap = $("#recentActivity");
    if (!wrap) return;
    try {
      const response = await apiFetch("/console/api/responses?limit=5");
      const payload = await readJSONResponse(response);
      const data = Array.isArray(payload.data) ? payload.data : [];
      wrap.replaceChildren();
      if (!data.length) {
        wrap.append(Object.assign(document.createElement("div"), { className: "activity-empty", textContent: "暂无请求" }));
        return;
      }
      for (const item of data) {
        const row = document.createElement("div");
        row.className = "activity-row";
        const chip = document.createElement("span");
        const failed = /fail|error|incomplete/i.test(item.status || "");
        chip.className = `chip ${failed ? "err" : "ok"}`;
        chip.textContent = failed ? "失败" : "完成";
        const label = document.createElement("span");
        label.className = "mono";
        label.textContent = item.model || "--";
        const status = document.createElement("span");
        status.className = "dim";
        status.textContent = item.status || "--";
        const time = document.createElement("time");
        time.textContent = formatDate(item.created_at);
        row.append(chip, label, status, time);
        wrap.append(row);
      }
    } catch (error) {
      wrap.replaceChildren(Object.assign(document.createElement("div"), { className: "activity-empty", textContent: error.message }));
    }
  }

  function scheduleHealthPoll(health) {
    const waitingForImport = health.auth_mode === "oauth" && health.auth_status === "missing";
    if (waitingForImport && state.healthPollAttempts < 6 && !state.healthPollTimer) {
      state.healthPollAttempts += 1;
      state.healthPollTimer = setTimeout(() => {
        state.healthPollTimer = null;
        loadHealth();
      }, 2000);
      return;
    }
    if (!waitingForImport) {
      state.healthPollAttempts = 0;
    }
    if (state.healthPollTimer && !waitingForImport) {
      clearTimeout(state.healthPollTimer);
      state.healthPollTimer = null;
    }
  }

  function renderAuth(health) {
    const mode = health.auth_mode || "oauth";
    $("#authUser").textContent = health.auth_user_id || "--";
    $("#authRefreshExpiry").textContent = formatDate(health.auth_refresh_expires_at);
    $("#authDetailStatus").textContent = statusLabel(health.auth_status);
    $("#loginButton").hidden = mode === "environment";
    $("#logoutButton").hidden = mode === "environment";
    $("#loginButton").textContent = health.auth_status === "valid" ? "重新授权 CodeFree" : "登录 CodeFree";
    if (mode === "environment") {
      $("#authPanelTitle").textContent = "由环境变量管理";
      $("#authPanelText").textContent = "当前授权来自服务端环境变量。控制台不会读取、展示或删除这些凭据。";
    } else if (health.auth_status === "valid") {
      $("#authPanelTitle").textContent = "CodeFree 已连接";
      $("#authPanelText").textContent = "网关会自动保存授权，并在 access token 到期前 60 秒刷新。";
    } else {
      $("#authPanelTitle").textContent = "等待 CodeFree 授权";
      $("#authPanelText").textContent = "点击登录后将在 CodeFree 网页完成授权，随后返回此控制台。";
    }
  }

  async function ensureModels() {
    if (!state.models.length) await loadModels(false);
    return state.models;
  }

  $("#refreshModels").addEventListener("click", () => refreshModelsFromUpstream());

  function activateTab(tab) {
    if (!tab) return;
    const scope = tab.closest(".output-panel") || tab.parentElement;
    scope.querySelectorAll(".resp-tab[data-target]").forEach((item) => {
      const active = item === tab;
      item.classList.toggle("on", active);
      const target = scope.querySelector("#" + item.dataset.target);
      if (target) target.hidden = !active;
    });
  }

  document.addEventListener("click", (event) => {
    const tab = event.target.closest(".resp-tab[data-target]");
    if (!tab) return;
    activateTab(tab);
  });

  $("#historySearch").addEventListener("input", () => {
    const query = $("#historySearch").value.trim().toLowerCase();
    $("#historyRows").querySelectorAll("tr[data-search]").forEach((row) => {
      row.hidden = query && !row.dataset.search.includes(query);
    });
  });

  async function refreshModelsFromUpstream() {
    const button = $("#refreshModels");
    const originalText = button.textContent;
    button.disabled = true;
    button.textContent = "正在从上游拉取…";
    try {
      const response = await apiFetch("/console/api/models/refresh", { method: "POST" });
      const payload = await readJSONResponse(response);
      const models = Array.isArray(payload.models) ? payload.models : [];
      // Re-fetch /v1/models so the table shows the full gateway view
      await loadModels(true);
      const newCount = models.length;
      toast(`已从上游刷新模型目录（${newCount} 个模型）`);
    } catch (error) {
      toast(error.message);
    } finally {
      button.disabled = false;
      button.textContent = originalText;
    }
  }

  async function loadModels(force) {
    const body = $("#modelRows");
    if (state.models.length && !force) {
      renderModels();
      return;
    }
    body.replaceChildren(emptyRow("正在加载模型目录…", 5));
    try {
      const response = await apiFetch("/v1/models");
      const payload = await readJSONResponse(response);
      state.models = Array.isArray(payload.data) ? payload.data : [];
      renderModels();
    } catch (error) {
      body.replaceChildren(emptyRow(error.message, 5));
      toast(error.message);
    }
  }

  function renderModels() {
    $("#modelSyncChip").textContent = "已同步 · " + new Date().toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" });
    const body = $("#modelRows");
    body.replaceChildren();
    if (!state.models.length) {
      body.append(emptyRow("目录为空", 5));
      renderIntegration();
      return;
    }
    const fragment = document.createDocumentFragment();
    for (const model of state.models) {
      const row = document.createElement("tr");
      const id = document.createElement("td");
      id.className = "model-name";
      id.textContent = model.id || model.name || "--";
      row.append(id);
      row.append(cell(formatTokens(model.context_length ?? model.context_window)));
      row.append(cell(formatTokens(model.max_input_tokens)));
      row.append(cell(formatTokens(model.max_output_tokens)));
      const capabilityCell = document.createElement("td");
      const capabilities = document.createElement("div");
      capabilities.className = "capability-list";
      const caps = model.capabilities || {};
      const labels = [
        [caps.image, "图片"],
        [caps.reasoning, "推理"],
        [caps.tools, "工具"],
      ];
      for (const [enabled, label] of labels) {
        if (!enabled) continue;
        const badge = document.createElement("span");
        badge.className = "capability";
        badge.textContent = label;
        capabilities.append(badge);
      }
      if (!capabilities.childElementCount) capabilities.append(document.createTextNode("基础文本"));
      capabilityCell.append(capabilities);
      row.append(capabilityCell);
      fragment.append(row);
    }
    body.append(fragment);
    populateModelSelects();
    renderIntegration();
  }

  function origin() {
    const url = new URL(location.origin);
    if (url.hostname.toLowerCase().replace(/\.$/, "") === "localhost") {
      url.hostname = "127.0.0.1";
    }
    return url.origin;
  }

  function integrationKey() {
    return "not-required";
  }

  function shellQuote(value) {
    return `'${String(value).replace(/'/g, `'\"'\"'`)}'`;
  }

  function selectedIntegrationModel() {
    const select = $("#integrationModel");
    return select?.value || state.models[0]?.id || state.models[0]?.name || "GLM-5.2";
  }

  function selectedIntegrationContext() {
    const model = selectedIntegrationModel();
    const selected = state.models.find((item) => (item.id || item.name) === model);
    return Number(selected?.context_window || selected?.context_length || 200000);
  }

  function renderModelInventory(inventoryID, selectedModel) {
    const inventory = document.getElementById(inventoryID);
    if (!inventory) return;
    inventory.replaceChildren();
    const uniqueModels = [...new Set(
      state.models
        .map((model) => model.id || model.name)
        .filter(Boolean),
    )];
    if (!uniqueModels.length) {
      const empty = document.createElement("span");
      empty.className = "codex-model-empty";
      empty.textContent = "连接网关后显示可切换模型";
      inventory.append(empty);
      return;
    }
    for (const modelID of uniqueModels) {
      const button = document.createElement("button");
      button.type = "button";
      button.className = "codex-model-chip";
      button.dataset.model = modelID;
      button.textContent = modelID;
      button.setAttribute("aria-pressed", String(modelID === selectedModel));
      button.classList.toggle("is-selected", modelID === selectedModel);
      button.addEventListener("click", () => {
        $("#integrationModel").value = modelID;
        renderIntegration();
      });
      inventory.append(button);
    }
  }

  function renderIntegration() {
    if (!$("#unixSetupCommand")) return;
    const base = origin();
    $("#unixSetupCommand").textContent = `bash <(curl -fsSL ${base}/setup.sh)`;
    $("#windowsSetupCommand").textContent = `irm ${base}/setup.ps1 | iex`;
    const key = integrationKey();
    const model = selectedIntegrationModel();
    const contextWindow = selectedIntegrationContext();
    renderModelInventory("codexModelInventory", model);
    $("#codexManual").textContent = [
      "# $CODEX_HOME/config.toml",
      `model = ${JSON.stringify(model)}`,
      'model_provider = "codefree2api"',
      'model_catalog_json = "~/.codex/codefree2api-models.json"',
      "",
      "[model_providers.codefree2api]",
      'name = "CodeFree2API"',
      `base_url = ${JSON.stringify(`${base}/v1`)}`,
      'wire_api = "responses"',
      `experimental_bearer_token = ${JSON.stringify(key)}`,
    ].join("\n");
    $("#claudeManual").textContent = [
      `export ANTHROPIC_BASE_URL=${shellQuote(base)}`,
      `export ANTHROPIC_AUTH_TOKEN=${shellQuote(key)}`,
      `export ANTHROPIC_MODEL=${shellQuote(model)}`,
      `export ANTHROPIC_DEFAULT_OPUS_MODEL=${shellQuote(model)}`,
      `export ANTHROPIC_DEFAULT_SONNET_MODEL=${shellQuote(model)}`,
      `export ANTHROPIC_DEFAULT_HAIKU_MODEL=${shellQuote(model)}`,
      `export CLAUDE_CODE_SUBAGENT_MODEL=${shellQuote(model)}`,
      `export CLAUDE_CODE_MAX_CONTEXT_TOKENS=${contextWindow}`,
      "export CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT=1",
      "export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
      "claude",
    ].join("\n");
    const contextLimit = Number(contextWindow) || 128000;
    const maxOutput = Math.min(contextLimit, 8192);
    const modelID = selectedIntegrationModel();
    const selectedModel = state.models.find((item) => (item.id || item.name) === modelID);
    const caps = selectedModel?.capabilities || {};
    const inputModalities = ["text"];
    if (caps.image) inputModalities.push("image");
    const modelEntry = {
      id: modelID,
      name: modelID,
      reasoning: Boolean(caps.reasoning),
      input: inputModalities,
      contextWindow: contextLimit,
      maxTokens: maxOutput,
      cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
    };
    const omoConfig = {
      providers: {
        openai: {
          baseUrl: `${base}/v1`,
          api: "openai-completions",
          whitelist: [modelID],
          models: [modelEntry],
        },
      },
    };
    $("#omoManual").textContent = [
      "// ~/.omo/agent/models.json — override 内置 openai provider，",
      "// whitelist 中加入其余网关模型即可；文件为严格 JSON，粘贴时去掉注释。",
      JSON.stringify(omoConfig, null, 2),
      "",
      "// 环境变量需要一个占位 key（网关默认无需鉴权）：",
      "//   export OPENAI_API_KEY=codefree2api-local-no-auth",
    ].join("\n");
    $("#sdkManual").textContent = [
      "from openai import OpenAI",
      "",
      "client = OpenAI(",
      `    base_url=${JSON.stringify(`${base}/v1`)},`,
      `    api_key=${JSON.stringify(key)},`,
      ")",
      "",
      "response = client.responses.create(",
      `    model=${JSON.stringify(model)},`,
      '    input="用一句话介绍这个网关。",',
      ")",
      "print(response.output_text)",
    ].join("\n");
    $("#curlManual").textContent = [
      `curl ${shellQuote(`${base}/v1/responses`)} \\`,
      "  -H 'Content-Type: application/json' \\",
      `  -d '{"model":${JSON.stringify(model)},"input":"你好","stream":false}'`,
      "",
      "# 网关无需鉴权，直接发送请求即可。",
      "# Anthropic Messages：POST /v1/messages",
    ].join("\n");
  }

  function selectToolTab(name) {
    if (!["codex", "claude", "omo", "sdk", "curl"].includes(name)) return;
    state.integrationTab = name;
    $$(".tool-tab").forEach((button) => {
      const active = button.dataset.tool === name;
      button.classList.toggle("is-active", active);
      button.setAttribute("aria-selected", String(active));
    });
    $$(".tool-panel").forEach((panel) => {
      const active = panel.dataset.toolPanel === name;
      panel.classList.toggle("is-active", active);
      panel.hidden = !active;
    });
  }

  async function copyText(text) {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return;
    }
    const area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.opacity = "0";
    document.body.append(area);
    area.select();
    const copied = document.execCommand("copy");
    area.remove();
    if (!copied) throw new Error("浏览器拒绝访问剪贴板");
  }

  $$(".tool-tab").forEach((button) => {
    button.addEventListener("click", () => selectToolTab(button.dataset.tool));
  });
  $$(".copy-button").forEach((button) => {
    button.addEventListener("click", async () => {
      const target = document.getElementById(button.dataset.copyTarget);
      if (!target?.textContent) return;
      try {
        await copyText(target.textContent);
        toast("已复制");
      } catch (error) {
        toast(error.message);
      }
    });
  });
  $("#integrationModel").addEventListener("change", renderIntegration);

  function formatTokens(value) {
    const number = Number(value);
    if (!Number.isFinite(number) || number <= 0) return "--";
    if (number >= 1_000_000) return `${(number / 1_000_000).toFixed(number % 1_000_000 ? 1 : 0)}M`;
    if (number >= 1_000) return `${(number / 1_000).toFixed(number % 1_000 ? 1 : 0)}K`;
    return String(number);
  }

  function cell(text) {
    const td = document.createElement("td");
    td.textContent = text;
    return td;
  }

  function emptyRow(text, columns) {
    const row = document.createElement("tr");
    const td = document.createElement("td");
    td.colSpan = columns;
    td.className = "empty-cell";
    td.textContent = text;
    row.append(td);
    return row;
  }

  function populateModelSelects() {
    for (const selector of ["#chatModel", "#responseModel", "#integrationModel"]) {
      const select = $(selector);
      const previous = select.value;
      select.replaceChildren();
      if (!state.models.length) {
        const option = new Option("正在加载模型…", "");
        select.append(option);
        continue;
      }
      for (const model of state.models) {
        select.append(new Option(model.id || model.name, model.id || model.name));
      }
      if (previous && state.models.some((model) => (model.id || model.name) === previous)) {
        select.value = previous;
      }
    }
  }

  async function loadAliases() {
    const body = $("#aliasRows");
    try {
      const response = await apiFetch("/console/api/aliases");
      const payload = await readJSONResponse(response);
      state.aliasSupported = Array.isArray(payload.supported) ? payload.supported : [];
      state.aliases = Object.entries(payload.aliases || {}).map(([key, target]) => ({ key, target }));
      renderAliases();
    } catch (error) {
      body.replaceChildren(emptyRow(error.message, 3));
    }
  }

  function renderAliases() {
    const body = $("#aliasRows");
    body.replaceChildren();
    if (!state.aliases.length) {
      body.append(emptyRow("暂无别名，点击“添加别名”新建", 3));
      return;
    }
    const fragment = document.createDocumentFragment();
    for (const alias of state.aliases) fragment.append(aliasRow(alias));
    body.append(fragment);
  }

  function aliasRow(alias) {
    const row = document.createElement("tr");
    const keyCell = document.createElement("td");
    const keyInput = document.createElement("input");
    keyInput.type = "text";
    keyInput.className = "alias-key";
    keyInput.value = alias.key || "";
    keyInput.placeholder = "例如 gpt-5.6-sol";
    keyCell.append(keyInput);
    const targetCell = document.createElement("td");
    const targetSelect = document.createElement("select");
    targetSelect.className = "alias-target";
    for (const id of state.aliasSupported) targetSelect.append(new Option(id, id));
    if (state.aliasSupported.includes(alias.target)) targetSelect.value = alias.target;
    targetCell.append(targetSelect);
    const actionCell = document.createElement("td");
    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "mini-button danger";
    remove.textContent = "删除";
    remove.addEventListener("click", () => {
      row.remove();
      if (!$("#aliasRows").childElementCount) $("#aliasRows").append(emptyRow("暂无别名，点击“添加别名”新建", 3));
    });
    actionCell.append(remove);
    row.append(keyCell, targetCell, actionCell);
    return row;
  }

  $("#addAlias").addEventListener("click", () => {
    const body = $("#aliasRows");
    if (body.querySelector(".empty-cell")) body.replaceChildren();
    body.append(aliasRow({ key: "", target: state.aliasSupported[0] || "" }));
  });

  $("#saveAliases").addEventListener("click", async () => {
    const message = $("#aliasMessage");
    message.textContent = "";
    const aliases = {};
    for (const row of $$("#aliasRows tr")) {
      const keyInput = row.querySelector(".alias-key");
      const targetSelect = row.querySelector(".alias-target");
      if (!keyInput || !targetSelect) continue;
      const key = keyInput.value.trim();
      const target = targetSelect.value;
      if (!key) continue;
      if (!target) {
        message.textContent = `“${key}”需要选择目标模型`;
        return;
      }
      aliases[key] = target;
    }
    try {
      const response = await apiFetch("/console/api/aliases", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ aliases }),
      });
      const payload = await readJSONResponse(response);
      state.aliases = Object.entries(payload.aliases || {}).map(([key, target]) => ({ key, target }));
      renderAliases();
      toast("模型别名已保存");
    } catch (error) {
      message.textContent = error.message;
      toast(error.message);
    }
  });

  $("#chatImage").addEventListener("change", () => {
    const file = $("#chatImage").files?.[0];
    const preview = $("#chatImagePreview");
    if (!file) {
      preview.hidden = true;
      preview.removeAttribute("src");
      delete preview.dataset.fileName;
      return;
    }
    preview.dataset.fileName = `${file.name} · ${Math.ceil(file.size / 1024)} KB`;
    const reader = new FileReader();
    reader.addEventListener("load", () => {
      preview.src = String(reader.result || "");
      preview.hidden = false;
    });
    reader.readAsDataURL(file);
  });

  $("#responseImage").addEventListener("change", () => {
    const file = $("#responseImage").files?.[0];
    const preview = $("#responseImagePreview");
    if (!file) {
      preview.hidden = true;
      preview.removeAttribute("src");
      delete preview.dataset.fileName;
      return;
    }
    preview.dataset.fileName = `${file.name} · ${Math.ceil(file.size / 1024)} KB`;
    const reader = new FileReader();
    reader.addEventListener("load", () => {
      preview.src = String(reader.result || "");
      preview.hidden = false;
    });
    reader.readAsDataURL(file);
  });

  $("#chatForm").addEventListener("submit", async (event) => {
    event.preventDefault();
    const model = $("#chatModel").value;
    if (!model) return toast("请先加载模型");
    const messages = [];
    const system = $("#chatSystem").value.trim();
    if (system) messages.push({ role: "system", content: system });
    const user = $("#chatUser").value.trim();
    const imageURL = $("#chatImagePreview").hidden ? "" : $("#chatImagePreview").src;
    if (imageURL) {
      messages.push({
        role: "user",
        content: [
          { type: "text", text: user },
          { type: "image_url", image_url: { url: imageURL, detail: "high" } },
        ],
      });
    } else {
      messages.push({ role: "user", content: user });
    }
    const payload = {
      model,
      messages,
      stream: $("#chatStream").checked,
      temperature: Number($("#chatTemperature").value || 0),
    };
    const maxTokens = Number($("#chatMaxTokens").value);
    if (Number.isFinite(maxTokens) && maxTokens > 0) payload.max_tokens = maxTokens;
    await runChat(payload);
  });

  $("#chatAbort").addEventListener("click", () => state.chatController?.abort());

  $("#chatExampleBtn").addEventListener("click", () => {
    $("#chatSystem").value = "你是 API 网关测试助手，请用简洁中文回答。";
    $("#chatUser").value = "帮我解释一下 SSE 流式响应里 delta.content 和 usage 的区别。";
  });

  $("#responseExampleBtn").addEventListener("click", () => {
    $("#responseInput").value = "解释一下 Responses API 里 output item 的类型。";
    $("#responseInstructions").value = "你是 API 网关测试助手，请用简洁中文回答。";
  });

  async function runChat(payload) {
    state.chatController?.abort();
    const controller = new AbortController();
    state.chatController = controller;
    const started = performance.now();
    const chatEmpty = $("#chatEmptyState");
    if (chatEmpty) chatEmpty.hidden = true;
    $("#chatSend").disabled = true;
    $("#chatSend").textContent = "请求中…";
    $("#chatAbort").hidden = false;
    $("#chatElapsed").textContent = "耗时 0.0s";
    $("#chatContent").textContent = "";
    $("#chatReasoning").textContent = "";
    $("#chatTools").textContent = "无";
    $("#chatUsage").textContent = "--";
    activateTab($('.resp-tabs[data-tabs="chat"] .resp-tab[data-target="chatContentBlock"]'));
    const chatScroll = $("#chatOutputScroll");
    const tools = new Map();
    let chatElapsedTimer = setInterval(() => {
      $("#chatElapsed").textContent = `耗时 ${((performance.now() - started) / 1000).toFixed(1)}s`;
    }, 100);
    try {
      const response = await apiFetch("/v1/chat/completions", {
        method: "POST",
        headers: { "Content-Type": "application/json", Accept: payload.stream ? "text/event-stream" : "application/json" },
        body: JSON.stringify(payload),
        signal: controller.signal,
      });
      if (!response.ok) {
        const text = await response.text();
        let message = text;
        try { message = JSON.parse(text)?.error?.message || text; } catch {}
        throw new Error(message || `HTTP ${response.status}`);
      }
      if (!payload.stream) {
        const result = await readJSONResponse(response);
        const message = result.choices?.[0]?.message || {};
        appendText($("#chatContent"), message.content || "", "无正文");
        appendText($("#chatReasoning"), message.reasoning_content || "", "无");
        renderToolCalls($("#chatTools"), message.tool_calls);
        $("#chatUsage").textContent = JSON.stringify(result.usage || {}, null, 2);
      } else {
        await readSSE(response, (event) => {
          if (!event.data || event.data === "[DONE]") return;
          let chunk;
          try { chunk = JSON.parse(event.data); } catch { return; }
          if (chunk.error) throw new Error(chunk.error.message || "上游流式错误");
          for (const choice of chunk.choices || []) {
            const delta = choice.delta || {};
            if (delta.content) appendText($("#chatContent"), delta.content);
            if (delta.reasoning_content) appendText($("#chatReasoning"), delta.reasoning_content);
            for (const tool of delta.tool_calls || []) {
              const index = Number.isInteger(tool.index) ? tool.index : tools.size;
              const current = tools.get(index) || { id: "", type: "function", function: { name: "", arguments: "" } };
              if (tool.id) current.id = tool.id;
              if (tool.type) current.type = tool.type;
              if (tool.function?.name) current.function.name += tool.function.name;
              if (tool.function?.arguments) current.function.arguments += tool.function.arguments;
              tools.set(index, current);
              renderToolCalls($("#chatTools"), Array.from(tools.entries()).sort((a, b) => a[0] - b[0]).map(([, value]) => value));
            }
          }
          if (chunk.usage) {
            $("#chatUsage").textContent = JSON.stringify(chunk.usage, null, 2);
          }
        });
      }
    } catch (error) {
      if (error.name !== "AbortError") {
        appendText($("#chatContent"), `请求失败：${error.message}`, "请求失败");
        toast(error.message);
      } else {
        appendText($("#chatContent"), "\n[已中止]");
      }
    } finally {
      clearInterval(chatElapsedTimer);
      $("#chatElapsed").textContent = `耗时 ${((performance.now() - started) / 1000).toFixed(1)}s`;
      applyMarkdown("#chatContent", "#chatContentRendered", "#chatMarkdownToggle", state.chatMarkdown);
      $("#chatSend").disabled = false;
      $("#chatSend").textContent = "重新发送";
      $("#chatAbort").hidden = true;
      if (chatScroll) chatScroll.scrollTop = chatScroll.scrollHeight;
      if (state.chatController === controller) state.chatController = null;
    }
  }

  function appendText(node, text, fallback = "") {
    if (!text && !node.textContent) {
      node.textContent = fallback;
      return;
    }
    if (node.textContent === fallback) node.textContent = "";
    node.append(document.createTextNode(text));
    node.scrollTop = node.scrollHeight;
    const scroller = node.closest(".output-scroll-wrap");
    if (scroller) scroller.scrollTop = scroller.scrollHeight;
  }

  function renderToolCalls(node, calls) {
    if (!calls?.length) {
      node.textContent = "无";
      node.classList.add("subtle");
      return;
    }
    node.textContent = JSON.stringify(calls, null, 2);
    node.classList.remove("subtle");
  }

  $("#responsesForm").addEventListener("submit", async (event) => {
    event.preventDefault();
    const model = $("#responseModel").value;
    const inputText = $("#responseInput").value;
    const imageURL = $("#responseImagePreview").hidden ? "" : $("#responseImagePreview").src;
    if (!model || !inputText.trim()) return toast("模型和 input 不能为空");
    // When an image is attached, send input as an item array with
    // input_text + input_image blocks (OpenAI Responses API shape); the
    // gateway converts these to chat image_url content. Without an image,
    // keep the simple string input form.
    const input = imageURL
      ? [{
          role: "user",
          content: [
            { type: "input_text", text: inputText },
            { type: "input_image", image_url: { url: imageURL, detail: "high" } },
          ],
        }]
      : inputText;
    const payload = {
      model,
      input,
      store: $("#responseStore").checked,
      stream: $("#responseStream").checked,
    };
    const instructions = $("#responseInstructions").value.trim();
    const previous = $("#previousResponse").value.trim();
    const effort = $("#responseEffort").value;
    if (instructions) payload.instructions = instructions;
    if (previous) payload.previous_response_id = previous;
    if (effort) payload.reasoning = { effort };
    const rawTools = $("#responseTools").value.trim();
    if (rawTools) {
      try {
        payload.tools = JSON.parse(rawTools);
        if (!Array.isArray(payload.tools)) throw new Error("工具定义必须是数组");
      } catch (error) {
        return toast(`工具 JSON 无效：${error.message}`);
      }
    }
    await runResponse(payload);
  });

  $("#responseAbort").addEventListener("click", () => state.responseController?.abort());
  $("#copyResponseID").addEventListener("click", async () => {
    if (!state.responseID) return;
    try {
      await navigator.clipboard.writeText(state.responseID);
      toast("响应 ID 已复制");
    } catch {
      toast(state.responseID);
    }
  });

  async function runResponse(payload) {
    state.responseController?.abort();
    const controller = new AbortController();
    state.responseController = controller;
    const started = performance.now();
    setResponseID("");
    const responseEmpty = $("#responseEmptyState");
    if (responseEmpty) responseEmpty.hidden = true;
    $("#responseSend").disabled = true;
    $("#responseSend").textContent = "发送中…";
    $("#responseAbort").hidden = false;
    $("#responseContent").textContent = "";
    $("#responseToolsOutput").textContent = "无";
    $("#responseUsage").textContent = "--";
    $("#responseEvents").textContent = "--";
    activateTab($('.resp-tabs[data-tabs="responses"] .resp-tab[data-target="responseContentBlock"]'));
    const responseScroll = $("#responseOutputScroll");
    let responseElapsedTimer = setInterval(() => {
      $("#responseElapsed").textContent = `耗时 ${((performance.now() - started) / 1000).toFixed(1)}s`;
    }, 100);
    let fullText = "";
    let usage = null;
    let finalResponse = null;
    let functionCalls = [];
    try {
      const response = await apiFetch("/v1/responses", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Accept: payload.stream ? "text/event-stream" : "application/json",
        },
        body: JSON.stringify(payload),
        signal: controller.signal,
      });
      if (!response.ok) {
        const text = await response.text();
        let message = text;
        try { message = JSON.parse(text)?.error?.message || text; } catch {}
        throw new Error(message || `HTTP ${response.status}`);
      }
      if (!payload.stream) {
        finalResponse = await readJSONResponse(response);
        fullText = finalResponse.output_text || "";
        $("#responseContent").textContent = fullText || "无正文";
        functionCalls = (finalResponse.output || []).filter((item) => item.type === "function_call");
        renderToolCalls($("#responseToolsOutput"), functionCalls);
        $("#responseUsage").textContent = JSON.stringify(finalResponse.usage || {}, null, 2);
        setResponseID(finalResponse.id || "");
        $("#responseEvents").textContent = "非流式响应";
      } else {
        await readSSE(response, (event) => {
          const data = parseEventData(event.data);
          if (!data) return;
          const eventName = event.event || data.type || "message";
          $("#responseEvents").textContent = tail(`${$("#responseEvents").textContent === "--" ? "" : $("#responseEvents").textContent}${eventName} #${data.sequence_number ?? "-"}\n`, 5000);
          if (eventName === "response.created" && data.response) {
            setResponseID(data.response.id || "");
          } else if (eventName === "response.output_text.delta") {
            fullText += data.delta || "";
            $("#responseContent").textContent = fullText;
            if (responseScroll) responseScroll.scrollTop = responseScroll.scrollHeight;
          } else if (eventName === "response.completed" && data.response) {
            finalResponse = data.response;
            fullText = data.response.output_text || fullText;
            usage = data.response.usage || null;
            functionCalls = (data.response.output || []).filter((item) => item.type === "function_call");
            setResponseID(data.response.id || state.responseID);
          } else if (eventName === "error") {
            throw new Error(data.message || "Responses 流式错误");
          }
        });
        $("#responseContent").textContent = fullText || "无正文";
        renderToolCalls($("#responseToolsOutput"), functionCalls);
        $("#responseUsage").textContent = JSON.stringify(usage || {}, null, 2);
        if (finalResponse) {
          const outputText = (finalResponse.output || []).find((item) => item.type === "message")?.content?.[0]?.text;
          if (outputText) $("#responseContent").textContent = outputText;
        }
      }
    } catch (error) {
      if (error.name !== "AbortError") {
        $("#responseContent").textContent = `请求失败：${error.message}`;
        toast(error.message);
      } else {
        $("#responseContent").textContent = fullText + "\n[已中止]";
      }
    } finally {
      clearInterval(responseElapsedTimer);
      $("#responseElapsed").textContent = `耗时 ${((performance.now() - started) / 1000).toFixed(1)}s`;
      applyMarkdown("#responseContent", "#responseContentRendered", "#responseMarkdownToggle", state.responseMarkdown);
      $("#responseSend").disabled = false;
      $("#responseSend").textContent = "重新发送";
      $("#responseAbort").hidden = true;
      if (responseScroll) responseScroll.scrollTop = responseScroll.scrollHeight;
      if (state.responseController === controller) state.responseController = null;
    }
  }

  function setResponseID(id) {
    state.responseID = id || "";
    $("#responseID").textContent = id || "--";
    $("#copyResponseID").disabled = !id;
  }

  function tail(value, max) {
    return value.length > max ? value.slice(value.length - max) : value;
  }

  function parseEventData(raw) {
    if (!raw) return null;
    try {
      return JSON.parse(raw);
    } catch {
      return null;
    }
  }

  // --- Markdown rendering (正文 / Response 正文) ---

  function escapeHTML(value) {
    return String(value).replace(/[&<>"']/g, (ch) => ({
      "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[ch]));
  }

  function renderMarkdown(raw) {
    const codeBlocks = [];
    const codeSpans = [];
    let text = escapeHTML(raw);
    text = text.replace(/```([^\n`]*)\n?([\s\S]*?)```/g, (match, lang, code) => {
      const index = codeBlocks.length;
      codeBlocks.push({ lang: lang.trim(), code });
      return `\n\uE000B${index}\uE000\n`;
    });

    function inline(value) {
      return value
        .replace(/`([^`]+)`/g, (match, code) => {
          const index = codeSpans.length;
          codeSpans.push(code);
          return `\uE000I${index}\uE000`;
        })
        .replace(/\*\*\*([^*]+)\*\*\*/g, "<strong><em>$1</em></strong>")
        .replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>")
        .replace(/(^|[^*\w])\*([^*\n]+)\*(?!\w)/g, "$1<em>$2</em>")
        .replace(/(^|[\s(])_([^_\n]+)_(?=[\s).,;:!?]|$)/g, "$1<em>$2</em>")
        .replace(/~~([^~\n]+)~~/g, "<del>$1</del>")
        .replace(/\[([^\]]*)\]\((https?:\/\/[^\s)]+)\)/g, '<a href="$2" target="_blank" rel="noopener noreferrer">$1</a>')
        .replace(/\uE000I(\d+)\uE000/g, (match, index) => `<code>${codeSpans[Number(index)]}</code>`);
    }

    const lines = text.split("\n");
    const out = [];
    let paragraph = [];
    let list = null;
    let quote = [];
    let table = null;

    const flushParagraph = () => {
      if (paragraph.length) {
        out.push(`<p>${inline(paragraph.join("\n")).replace(/\n/g, "<br>")}</p>`);
        paragraph = [];
      }
    };
    const flushList = () => {
      if (list) {
        out.push(`<${list.tag}>${list.items.map((item) => `<li>${inline(item)}</li>`).join("")}</${list.tag}>`);
        list = null;
      }
    };
    const flushQuote = () => {
      if (quote.length) {
        out.push(`<blockquote><p>${inline(quote.join("\n")).replace(/\n/g, "<br>")}</p></blockquote>`);
        quote = [];
      }
    };
    const flushTable = () => {
      if (table) {
        const head = table.header.map((cell, i) => `<th style="text-align:${table.align[i]}">${inline(cell)}</th>`).join("");
        const body = table.rows.map((row) => `<tr>${row.map((cell, i) => `<td style="text-align:${table.align[i] || "left"}">${inline(cell)}</td>`).join("")}</tr>`).join("");
        out.push(`<table><thead><tr>${head}</tr></thead><tbody>${body}</tbody></table>`);
        table = null;
      }
    };
    const flushAll = () => { flushParagraph(); flushList(); flushQuote(); flushTable(); };
    const splitCells = (line) => {
      let cells = line.trim();
      if (cells.startsWith("|")) cells = cells.slice(1);
      if (cells.endsWith("|")) cells = cells.slice(0, -1);
      return cells.split("|").map((cell) => cell.trim());
    };

    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const blockToken = /^\uE000B(\d+)\uE000$/.exec(line);
      if (blockToken) {
        flushAll();
        const { lang, code } = codeBlocks[Number(blockToken[1])];
        out.push(`<pre class="md-pre"${lang ? ` data-lang="${lang}"` : ""}><code>${code.replace(/\n$/, "")}</code></pre>`);
        continue;
      }
      if (!line.trim()) {
        flushAll();
        continue;
      }
      const heading = /^(#{1,6})\s+(.*)$/.exec(line);
      if (heading) {
        flushAll();
        const level = heading[1].length;
        out.push(`<h${level}>${inline(heading[2].trim())}</h${level}>`);
        continue;
      }
      if (/^\s*([-*_])\s*(?:\1\s*){2,}$/.test(line)) {
        flushAll();
        out.push("<hr>");
        continue;
      }
      const quoted = /^&gt;\s?(.*)$/.exec(line);
      if (quoted) {
        flushParagraph(); flushList(); flushTable();
        quote.push(quoted[1]);
        continue;
      }
      const next = lines[i + 1] || "";
      if (line.includes("|") && /^\s*\|?[\s:]*-{2,}[-\s|:]*$/.test(next)) {
        flushAll();
        const align = splitCells(next).map((cell) => (cell.startsWith(":") && cell.endsWith(":")) ? "center" : cell.endsWith(":") ? "right" : "left");
        table = { header: splitCells(line), align, rows: [] };
        i++;
        continue;
      }
      if (table && line.includes("|")) {
        table.rows.push(splitCells(line));
        continue;
      }
      const ordered = /^\s*(\d+)[.)]\s+(.*)$/.exec(line);
      const unordered = /^\s*[-*+]\s+(.*)$/.exec(line);
      if (ordered || unordered) {
        flushParagraph(); flushQuote(); flushTable();
        const tag = ordered ? "ol" : "ul";
        const item = ordered ? ordered[2] : unordered[1];
        if (!list || list.tag !== tag) { flushList(); list = { tag, items: [] }; }
        list.items.push(item);
        continue;
      }
      if (list && /^\s{2,}\S/.test(line)) {
        list.items[list.items.length - 1] += ` ${line.trim()}`;
        continue;
      }
      flushList(); flushQuote(); flushTable();
      paragraph.push(line);
    }
    flushAll();
    return out.join("\n");
  }

  function applyMarkdown(preId, targetId, toggleId, enabled) {
    const pre = $(preId);
    const target = $(targetId);
    const toggle = $(toggleId);
    if (!pre || !target) return;
    const text = (pre.textContent || "").trim();
    const hasContent = Boolean(text) && text !== "等待请求" && text !== "无正文";
    if (toggle) {
      toggle.hidden = !hasContent;
      toggle.textContent = enabled ? "查看原文" : "渲染 Markdown";
    }
    if (!enabled || !hasContent) {
      target.hidden = true;
      target.replaceChildren();
      pre.hidden = false;
      return;
    }
    target.innerHTML = renderMarkdown(text);
    target.hidden = false;
    pre.hidden = true;
  }

  for (const [toggleId, preId, targetId, key] of [
    ["#chatMarkdownToggle", "#chatContent", "#chatContentRendered", "chatMarkdown"],
    ["#responseMarkdownToggle", "#responseContent", "#responseContentRendered", "responseMarkdown"],
  ]) {
    $(toggleId)?.addEventListener("click", () => {
      state[key] = !state[key];
      applyMarkdown(preId, targetId, toggleId, state[key]);
    });
  }

  async function readSSE(response, onEvent) {
    if (!response.body) throw new Error("浏览器不支持流式读取");
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";
    try {
      while (true) {
        const { value, done } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, "\n");
        let boundary;
        while ((boundary = buffer.indexOf("\n\n")) >= 0) {
          const block = buffer.slice(0, boundary);
          buffer = buffer.slice(boundary + 2);
          const event = parseSSEBlock(block);
          if (event) await onEvent(event);
        }
      }
      buffer += decoder.decode();
      if (buffer.trim()) {
        const event = parseSSEBlock(buffer.replace(/\r\n/g, "\n"));
        if (event) await onEvent(event);
      }
    } finally {
      reader.releaseLock();
    }
  }

  function parseSSEBlock(block) {
    let event = "message";
    const data = [];
    for (const line of block.split("\n")) {
      if (line.startsWith(":")) continue;
      if (line.startsWith("event:")) event = line.slice(6).trim();
      if (line.startsWith("data:")) data.push(line.slice(5).trimStart());
    }
    if (!data.length) return null;
    return { event, data: data.join("\n") };
  }

  $("#refreshHistory").addEventListener("click", () => loadHistory(true));
  $("#historyMore").addEventListener("click", () => loadHistory(false));

  async function loadHistory(reset) {
    if (state.historyLoading) return;
    state.historyLoading = true;
    const body = $("#historyRows");
    if (reset) {
      state.historyCursor = 0;
      body.replaceChildren(emptyRow("正在加载响应历史…", 7));
      $("#historyMore").hidden = true;
    }
    try {
      const query = new URLSearchParams({ limit: "50" });
      if (!reset && state.historyCursor) query.set("cursor", String(state.historyCursor));
      const response = await apiFetch(`/console/api/responses?${query}`);
      const payload = await readJSONResponse(response);
      if (reset) body.replaceChildren();
      const data = Array.isArray(payload.data) ? payload.data : [];
      if (!data.length && reset) {
        body.replaceChildren(emptyRow("暂无响应", 7));
      } else {
        for (const item of data) body.append(historyRow(item));
      }
      state.historyCursor = Number(payload.next_cursor || 0);
      $("#historyMore").hidden = !state.historyCursor;
    } catch (error) {
      body.replaceChildren(emptyRow(error.message, 7));
      toast(error.message);
    } finally {
      state.historyLoading = false;
    }
  }

  function historyRow(item) {
    const row = document.createElement("tr");
    row.dataset.search = (item.id + " " + (item.model || "") + " " + (item.status || "")).toLowerCase();
    const id = document.createElement("td");
    id.className = "history-id";
    id.title = item.id;
    id.textContent = item.id;
    row.append(id);
    row.append(cell(item.model || "--"));
    row.append(cell(item.status || "--"));
    row.append(cell(formatDate(item.created_at)));
    row.append(cell(formatDate(item.expires_at)));
    row.append(cell(item.parent_response_id || "—"));
    const actions = document.createElement("td");
    const group = document.createElement("div");
    group.className = "history-actions";
    const open = document.createElement("button");
    open.type = "button";
    open.className = "mini-button";
    open.textContent = "打开";
    open.addEventListener("click", () => openHistory(item.id));
    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "mini-button danger";
    remove.textContent = "删除";
    remove.addEventListener("click", () => deleteHistory(item.id));
    group.append(open, remove);
    actions.append(group);
    row.append(actions);
    return row;
  }

  async function openHistory(id) {
    $("#historyDetailID").textContent = id;
    $("#historyDetail").textContent = "正在加载…";
    $("#historyDialog").showModal();
    try {
      const response = await apiFetch(`/v1/responses/${encodeURIComponent(id)}`);
      const payload = await readJSONResponse(response);
      $("#historyDetail").textContent = JSON.stringify(payload, null, 2);
    } catch (error) {
      $("#historyDetail").textContent = error.message;
    }
  }

  async function deleteHistory(id) {
    if (!confirm("删除该响应及其全部后代响应？此操作不可恢复。")) return;
    try {
      const response = await apiFetch(`/v1/responses/${encodeURIComponent(id)}`, { method: "DELETE" });
      if (!response.ok) await readJSONResponse(response);
      toast("响应链已删除");
      await loadHistory(true);
    } catch (error) {
      toast(error.message);
    }
  }

  $("#historyClose").addEventListener("click", () => $("#historyDialog").close());
  const AUTH_WINDOW_NAME = "codefree2api-auth";
  const AUTH_WINDOW_FEATURES = "popup,width=520,height=640,noopener=no";
  let authWindow = null;
  let authPollTimer = null;
  let authFlowDone = false;

  function stopAuthPoll() {
    if (authPollTimer) {
      clearInterval(authPollTimer);
      authPollTimer = null;
    }
  }

  // 研发云的网页桥接会把回调放进隐藏 iframe，完成页无法把消息发回控制台。
  // 因此控制台主动轮询网关：回调消费掉一次性 state 后即视为完成。
  // 注意：弹窗跨域导航后，控制台持有的引用会变成失效代理
  // （closed 误报 true、close() 无效），所以完成时按窗口名取回再关闭。
  function pollAuthorization(authState, wasValid) {
    stopAuthPoll();
    authFlowDone = false;
    $("#authMessage").textContent = "已打开研发云授权窗口，完成登录后此处会自动刷新…";
    let attempts = 0;
    authPollTimer = setInterval(async () => {
      if (authFlowDone) return stopAuthPoll();
      attempts += 1;
      if (attempts > 180) return stopAuthPoll();
      let payload;
      try {
        const response = await fetch("/auth/codefree/status?state=" + encodeURIComponent(authState), {
          headers: { Accept: "application/json" },
        });
        payload = await readJSONResponse(response);
      } catch {
        return;
      }
      if (!payload.completed) return;
      stopAuthPoll();
      authFlowDone = true;
      $("#authMessage").textContent = "";
      await loadHealth();
      if (!wasValid && state.health?.auth_status === "valid") {
        toast("CodeFree 授权完成");
      }
    }, 2000);
  }

  window.addEventListener("message", (event) => {
    if (event.origin !== location.origin) return;
    const data = event.data;
    if (!data || data.source !== "codefree2api-auth") return;
    authFlowDone = true;
    stopAuthPoll();
    $("#authMessage").textContent = "";
    if (authWindow) {
      try {
        authWindow.close();
      } catch {
        // The popup may already be closed.
      }
      authWindow = null;
    }
    if (!data.ok) toast(data.message || "CodeFree 授权未完成");
    $("#loginButton").disabled = false;
    loadHealth();
  });

  $("#loginButton").addEventListener("click", async () => {
    const message = $("#authMessage");
    message.textContent = "";
    $("#loginButton").disabled = true;
    let popup = null;
    try {
      try {
        popup = window.open("", AUTH_WINDOW_NAME, AUTH_WINDOW_FEATURES);
      } catch {
        popup = null;
      }
      const response = await fetch("/auth/codefree/start", {
        method: "POST",
        headers: { Accept: "application/json" },
      });
      const payload = await readJSONResponse(response);
      if (!payload.authorization_url) throw new Error("授权地址为空");
      if (payload.state) pollAuthorization(payload.state, state.health?.auth_status === "valid");
      if (popup && !popup.closed) {
        authWindow = popup;
        popup.location.assign(payload.authorization_url);
        $("#loginButton").disabled = false;
        return;
      }
      // The popup was blocked; fall back to navigating this tab.
      location.assign(payload.authorization_url);
    } catch (error) {
      if (popup) {
        try {
          popup.close();
        } catch {
          // Ignore.
        }
      }
      authWindow = null;
      message.textContent = error.message;
      $("#loginButton").disabled = false;
    }
  });

  $("#logoutButton").addEventListener("click", async () => {
    if (!confirm("删除网关自己的 CodeFree 授权文件？")) return;
    const message = $("#authMessage");
    message.textContent = "";
    try {
      const response = await fetch("/auth/codefree/logout", { method: "POST" });
      if (!response.ok) await readJSONResponse(response);
      toast("本地 CodeFree 授权已删除");
      state.models = [];
      await loadHealth();
    } catch (error) {
      message.textContent = error.message;
    }
  });

  let toastTimer;
  function toast(message) {
    const node = $("#toast");
    node.textContent = message;
    node.classList.add("is-visible");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => node.classList.remove("is-visible"), 3200);
  }

  function initialize() {
    let initial = location.hash.slice(1);
    if (location.pathname === "/auth/codefree") initial = "auth";
    switchView(initial || "overview", false);
  }

  initialize();
})();
