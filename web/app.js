/* SNMP Tool — front-end controller (no framework, offline friendly) */
(function () {
  "use strict";

  const $ = (sel) => document.querySelector(sel);
  const $$ = (sel) => Array.from(document.querySelectorAll(sel));

  const state = {
    op: "get",
    tab: "query",
    results: [],
    lastResult: null,
    selectedOid: null,
    selectedNode: null,
    module: "",
    notifyKind: "v2",
    trapRunning: false,
    seenEvents: new Set(),
    events: [],
    treeCache: new Map(),
  };

  const KIND_LABEL = {
    scalar: "标量",
    table: "表",
    entry: "行",
    column: "列",
    notification: "通知",
    node: "",
  };

  /* ---------------- utilities ---------------- */

  function setStatus(text, kind) {
    const box = $("#status-text");
    box.textContent = text;
    box.className = kind === "err" ? "err" : kind === "ok" ? "ok" : "";
  }

  function setPill(text, kind) {
    const p = $("#pill");
    p.textContent = text;
    p.className = "pill" + (kind ? " " + kind : "");
  }

  async function api(path, body) {
    const opt = body
      ? { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }
      : {};
    const res = await fetch(path, opt);
    const data = await res.json().catch(() => ({ error: "响应解析失败" }));
    if (!res.ok) throw new Error(data.error || res.statusText);
    return data;
  }

  function escapeHtml(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, (c) => ({
      "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[c]));
  }

  function shortOid(oid) {
    const parts = String(oid).split(".");
    return parts.length > 6 ? "…" + parts.slice(-3).join(".") : oid;
  }

  function tagFor(kind) {
    if (!KIND_LABEL[kind]) return "";
    return `<span class="tag ${kind}">${KIND_LABEL[kind]}</span>`;
  }

  /* ---------------- preferences ---------------- */

  const PREF_KEYS = ["host", "port", "version", "community", "v3-user", "v3-level",
    "v3-auth", "v3-authpass", "v3-priv", "v3-privpass", "v3-context", "v3-ctxengine",
    "v3-engine", "timeout", "retries", "maxrep", "maxrows", "trap-port"];

  // stateDoc holds the persisted {prefs, session} document; stateLoaded gates
  // writes until the initial GET /api/state finished so an early save can
  // never overwrite the previous session with defaults.
  let stateDoc = null;
  let stateLoaded = false;
  let stateChain = Promise.resolve();

  function snapshotPrefs() {
    const data = {};
    PREF_KEYS.forEach((id) => { const el = document.getElementById(id); if (el) data[id] = el.value; });
    return data;
  }

  function loadPrefs() {
    let data = stateDoc && stateDoc.prefs;
    if (!data) {
      try { data = JSON.parse(localStorage.getItem("snmptool.prefs") || "null"); } catch (_) {}
    }
    if (!data) return;
    PREF_KEYS.forEach((id) => {
      if (data[id] != null) {
        const el = document.getElementById(id);
        if (el) el.value = data[id];
      }
    });
  }

  /* ---------------- session persistence ----------------
     The local server binds a random port per launch, so page-origin
     localStorage cannot survive a restart. The complete working state
     (connection/v3 prefs, active tab, operation, OID input, SET variables,
     last query result, Trap send fields/varbinds, receiver users, received
     events, MIB library and selected node) is posted to /api/state, which
     writes it to a file under the user's config directory; localStorage is
     kept as a best-effort mirror for browser mode. */

  async function loadRemoteState() {
    try {
      const res = await fetch("/api/state", { cache: "no-store" });
      if (res.ok) {
        const doc = await res.json();
        if (doc && typeof doc === "object" && (doc.prefs || doc.session)) stateDoc = doc;
      }
    } catch (_) {}
    stateLoaded = true;
  }

  const SESSION_KEY = "snmptool.session";
  const SESSION_MAX_EVENTS = 300;
  let saveTimer = null;

  function rawVarRows(container) {
    return Array.from(container.querySelectorAll(".vb-row")).map((r) => ({
      oid: r.querySelector(".v-oid").value,
      type: r.querySelector(".v-type").value,
      value: r.querySelector(".v-value").value,
    }));
  }

  function rawUserRows() {
    return Array.from($("#user-rows").querySelectorAll(".vb-row")).map((r) => ({
      user: r.querySelector(".v-user").value,
      auth: r.querySelector(".v-auth").value,
      authPass: r.querySelector(".v-authpass").value,
      priv: r.querySelector(".v-priv").value,
      privPass: r.querySelector(".v-privpass").value,
    })).filter((u) => u.user || u.authPass || u.privPass);
  }

  function cleanEventsForSave() {
    return state.events.slice(0, SESSION_MAX_EVENTS).map((ev) => {
      const copy = Object.assign({}, ev);
      if (typeof copy.id === "string" && copy.id.indexOf("saved-") === 0) copy.id = copy.id.slice(6);
      return copy;
    });
  }

  function snapshotSession() {
    return {
      v: 1,
      tab: state.tab,
      op: state.op,
      module: state.module || "",
      selectedOid: state.selectedOid || "",
      search: $("#mib-search").value.trim(),
      oids: $("#oids").value,
      setRows: rawVarRows($("#set-rows")),
      notifyKind: state.notifyKind,
      notifyOid: $("#notify-oid").value,
      v1: {
        enterprise: $("#v1-enterprise").value,
        agent: $("#v1-agent").value,
        generic: $("#v1-generic").value,
        specific: $("#v1-specific").value,
      },
      notifyRows: rawVarRows($("#notify-rows")),
      trapTcp: $("#trap-tcp").checked,
      trapUsers: rawUserRows(),
      results: state.lastResult,
      events: cleanEventsForSave(),
    };
  }

  // writeLocalMirror keeps a localStorage copy for browser mode; when the
  // quota is exceeded the bulky history (events, then result rows) is trimmed.
  function writeLocalMirror(doc) {
    try { localStorage.setItem("snmptool.prefs", JSON.stringify(doc.prefs)); } catch (_) {}
    try {
      localStorage.setItem(SESSION_KEY, JSON.stringify(doc.session));
      return;
    } catch (_) {}
    try {
      const slim = Object.assign({}, doc.session);
      slim.events = [];
      if (slim.results) slim.results = Object.assign({}, slim.results, { vars: (slim.results.vars || []).slice(0, 300) });
      localStorage.setItem(SESSION_KEY, JSON.stringify(slim));
      return;
    } catch (_) {}
    try {
      const minimal = Object.assign({}, doc.session, { events: [], results: null });
      localStorage.setItem(SESSION_KEY, JSON.stringify(minimal));
    } catch (_) {}
  }

  // flushState snapshots prefs + session and writes them through the local
  // backend (which mirrors the document to disk). Requests are chained so
  // writes stay ordered; keepalive lets the last write survive page unload.
  function flushState() {
    clearTimeout(saveTimer);
    saveTimer = null;
    if (!stateLoaded || !document.getElementById("tab-query")) return stateChain;
    const doc = {
      version: 1,
      savedAt: new Date().toISOString(),
      prefs: snapshotPrefs(),
      session: snapshotSession(),
    };
    writeLocalMirror(doc);
    stateDoc = doc;
    stateChain = stateChain.then(() =>
      fetch("/api/state", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(doc),
        keepalive: true,
      }).catch(() => {})
    );
    return stateChain;
  }

  function saveSession() { return flushState(); }
  function savePrefs() { return flushState(); }

  function scheduleSave() {
    if (!document.getElementById("tab-query")) return;
    clearTimeout(saveTimer);
    saveTimer = setTimeout(flushState, 250);
  }

  function loadSession() {
    let data = stateDoc && stateDoc.session;
    if (!data) {
      try { data = JSON.parse(localStorage.getItem(SESSION_KEY) || "null"); } catch (_) {}
    }
    return data && typeof data === "object" ? data : {};
  }

  function restoreSessionFields(s) {
    if (typeof s.module === "string") state.module = s.module;
    if (typeof s.oids === "string") $("#oids").value = s.oids;
    if (s.op && document.querySelector(`#ops button[data-op="${s.op}"]`)) state.op = s.op;
    if (["v2", "inform", "v1"].indexOf(s.notifyKind) >= 0) state.notifyKind = s.notifyKind;
    if (typeof s.notifyOid === "string") $("#notify-oid").value = s.notifyOid;
    if (s.v1) {
      if (typeof s.v1.enterprise === "string") $("#v1-enterprise").value = s.v1.enterprise;
      if (typeof s.v1.agent === "string") $("#v1-agent").value = s.v1.agent;
      if (typeof s.v1.generic === "string") $("#v1-generic").value = s.v1.generic;
      if (typeof s.v1.specific === "string") $("#v1-specific").value = s.v1.specific;
    }
    if (Array.isArray(s.setRows)) s.setRows.forEach((r) => addSetRow(r.oid || "", r.type || "auto", r.value || ""));
    if (Array.isArray(s.notifyRows) && s.notifyRows.length) {
      s.notifyRows.forEach((r) => makeVarRow($("#notify-rows"), { oid: r.oid || "", type: r.type || "auto", value: r.value || "" }));
    }
    if (typeof s.trapTcp === "boolean") $("#trap-tcp").checked = s.trapTcp;
    if (Array.isArray(s.trapUsers)) s.trapUsers.forEach((u) => addUserRow(u.user || "", u.auth || "SHA", u.authPass || "", u.priv || "AES", u.privPass || ""));
  }

  function config() {
    const version = $("#version").value;
    const op = state.op;
    return {
      host: $("#host").value.trim(),
      port: parseInt($("#port").value, 10) || 161,
      version,
      community: $("#community").value,
      transport: "udp",
      user: $("#v3-user").value.trim(),
      securityLevel: $("#v3-level").value,
      authProtocol: $("#v3-auth").value,
      authPass: $("#v3-authpass").value,
      privProtocol: $("#v3-priv").value,
      privPass: $("#v3-privpass").value,
      contextName: $("#v3-context").value.trim(),
      contextEngineId: $("#v3-ctxengine").value.trim(),
      engineId: $("#v3-engine").value.trim(),
      timeoutMs: parseInt($("#timeout").value, 10) || 3000,
      retries: parseInt($("#retries").value, 10) || 0,
      maxRepetitions: parseInt($("#maxrep").value, 10) || 10,
      maxRows: op === "walk" || op === "subtree" ? (parseInt($("#maxrows").value, 10) || 2000) : 0,
      maxOids: 20,
    };
  }

  /* ---------------- tab switching ---------------- */

  function applyTabClasses(name) {
    $$("#tabs button").forEach((b) => b.classList.toggle("active", b.dataset.tab === name));
    $$(".panel").forEach((p) => p.classList.toggle("active", p.id === "tab-" + name));
  }

  function switchTab(name) {
    if (!document.getElementById("tab-" + name)) return;
    state.tab = name;
    applyTabClasses(name);
    syncTopbar();
    if (name === "mib") refreshModules();
    saveSession();
  }

  /* ---------------- MIB tree ---------------- */

  async function loadInfo() {
    try {
      const info = await api("/api/info");
      $("#mib-stats").textContent = `${info.modules} 个模块 · ${info.nodes} 个节点`;
      const badge = $("#brand-ver");
      if (badge) badge.textContent = `v${info.version}`;
      const aboutVer = $("#about-ver");
      if (aboutVer) aboutVer.textContent = `v${info.version}`;
      $("#status-version").textContent = `v${info.version}${info.trapRunning ? " · Trap 监听 " + info.trapPort : ""}`;
      setTrapState(info.trapRunning, info.trapPort, info.trapCount);
    } catch (e) {
      setStatus("无法读取运行信息：" + e.message, "err");
    }
  }

  function nodeLabel(name, oid) {
    if (name && name !== oid) return name;
    return "";
  }

  function treeKey(oid) {
    return (state.module || "") + "|" + (oid || "");
  }

  async function buildChildren(oid, container) {
    const key = treeKey(oid);
    if (state.treeCache.has(key)) {
      renderNodes(state.treeCache.get(key), container);
      return;
    }
    const loading = document.createElement("div");
    loading.className = "tree-loading";
    loading.textContent = "加载中…";
    container.appendChild(loading);
    try {
      const qs = new URLSearchParams();
      if (state.module) qs.set("module", state.module);
      if (oid) qs.set("oid", oid);
      const q = qs.toString();
      const data = await api("/api/mib/tree" + (q ? "?" + q : ""));
      state.treeCache.set(key, data.children || []);
      loading.remove();
      renderNodes(data.children || [], container);
    } catch (e) {
      loading.textContent = "加载失败：" + e.message;
    }
  }

  function renderNodes(nodes, container) {
    if (!nodes.length) {
      const empty = document.createElement("div");
      empty.className = "tree-loading";
      empty.textContent = "没有可显示的节点";
      container.appendChild(empty);
      return;
    }
    nodes.forEach((n) => container.appendChild(makeTreeNode(n)));
  }

  // queryOidFor picks the OID to send: scalars live at .0, walks start at the
  // node itself.
  function queryOidFor(node, op) {
    const walkLike = op === "walk" || op === "subtree" || op === "getnext" || op === "bulkwalk";
    if (!walkLike && node.kind === "scalar") return node.oid + ".0";
    return node.oid;
  }

  function makeTreeNode(n) {
    const wrap = document.createElement("div");
    const row = document.createElement("div");
    row.className = "tree-node" + (n.name === n.oid ? " unknown" : "");
    row.dataset.oid = n.oid;
    row.dataset.name = n.name;
    row.__node = n;
    row.__hasChild = !!n.hasChild;

    const twist = document.createElement("span");
    twist.className = "twist" + (n.hasChild ? "" : " leaf");
    twist.textContent = "▸";

    const label = document.createElement("span");
    label.className = "label";
    label.textContent = n.name || n.oid;

    const badge = document.createElement("span");
    badge.className = "badge";
    badge.textContent = KIND_LABEL[n.kind] || "";

    row.append(twist, label, badge);
    wrap.appendChild(row);

    const kids = document.createElement("div");
    kids.className = "tree-children";
    wrap.appendChild(kids);

    function toggle(open) {
      const wantOpen = open != null ? open : !kids.classList.contains("open");
      kids.classList.toggle("open", wantOpen);
      twist.textContent = wantOpen ? "▾" : "▸";
      if (wantOpen && !kids.dataset.loaded) {
        kids.dataset.loaded = "1";
        buildChildren(n.oid, kids);
      }
    }
    row.__toggle = toggle;

    twist.addEventListener("click", (ev) => { ev.stopPropagation(); if (n.hasChild) toggle(); });
    row.addEventListener("click", () => selectNode(row, n));
    row.addEventListener("dblclick", () => {
      $("#oids").value = queryOidFor(n, state.op === "set" ? "get" : state.op);
      if (state.op === "set") { state.op = "get"; updateOpUI(); }
      runQuery();
    });
    return wrap;
  }

  function selectNode(row, node) {
    $$(".tree-node.selected").forEach((r) => r.classList.remove("selected"));
    row.classList.add("selected");
    state.selectedOid = node.oid;
    state.selectedNode = node;
    const box = $("#oids");
    const oidToUse = queryOidFor(node, state.op);
    box.value = oidToUse;
    box.focus();
    setStatus(`已选择 ${node.name || node.oid} (${oidToUse})`);
    loadNodeDetail(node.oid);
    saveSession();
  }

  /* ---------------- node detail ---------------- */

  function hideNodeDetail() {
    const box = $("#node-detail");
    box.classList.add("hidden");
    box.innerHTML = "";
    state.selectedNode = null;
    state.selectedOid = null;
  }

  async function loadNodeDetail(oid) {
    const box = $("#node-detail");
    box.classList.remove("hidden");
    box.innerHTML = '<div class="tree-loading" style="padding-left:0">读取节点信息…</div>';
    try {
      const data = await api("/api/mib/node?oid=" + encodeURIComponent(oid));
      if (state.selectedOid !== oid) return; // another node was clicked meanwhile
      renderNodeDetail(data);
    } catch (e) {
      box.innerHTML = `<div class="err-text">读取节点信息失败：${escapeHtml(e.message)}</div>`;
    }
  }

  function renderNodeDetail(data) {
    const box = $("#node-detail");
    const node = data.node || {};
    const oid = data.oid || node.oid || "";
    const name = data.baseName || node.name || data.name || oid;
    const kind = node.kind || "";
    const baseOid = node.oid || oid;
    const isInstance = !!data.suffix || (node.oid && oid && oid !== node.oid);
    const instOid = isInstance ? oid : (kind === "scalar" ? baseOid + ".0" : baseOid);

    const rows = [];
    const push = (k, v, plain) => {
      if (v === undefined || v === null || v === "") return;
      rows.push(`<dt>${k}</dt><dd class="${plain ? "plain" : ""}">${escapeHtml(String(v))}</dd>`);
    };
    push("OID", baseOid);
    push("模块", node.module);
    push("宏", node.macro);
    push("语法", node.syntax);
    if (node.baseType && node.baseType !== node.syntax) push("基础类型", node.baseType);
    push("访问", node.access, true);
    push("状态", node.status, true);
    push("单位", node.units, true);
    push("默认值", node.defVal);
    if (Array.isArray(node.index) && node.index.length) push("索引", node.index.join(", "));
    if (Array.isArray(node.augments) && node.augments.length) push("扩充", node.augments.join(", "));
    if (data.suffix) push("实例后缀", "." + data.suffix);
    push("实例 OID", instOid);

    const desc = node.desc || "";
    const unknownNote = data.unknown
      ? '<div class="detail-hint">MIB 库中没有该 OID 的定义，值以设备返回为准。</div>'
      : "";
    box.innerHTML = `
      <div class="detail-head">
        <span class="detail-name" title="${escapeHtml(name)}">${escapeHtml(name)}</span>
        ${kind ? `<span class="tag ${escapeHtml(kind)}">${KIND_LABEL[kind] || escapeHtml(kind)}</span>` : ""}
        <button class="detail-close" data-act="close" title="关闭详情">×</button>
      </div>
      ${unknownNote}
      ${rows.length ? `<dl class="detail-kv">${rows.join("")}</dl>` : ""}
      ${desc ? `<div class="detail-desc">${escapeHtml(desc)}</div>` : ""}
      <div class="detail-actions">
        <button class="primary" data-act="run" title="填入 OID 并立即执行当前查询命令">查询该节点</button>
        <button class="ghost" data-act="fill" title="只填入 OID，不执行">填入查询</button>
        <button class="ghost" data-act="copy" title="复制实例 OID">复制 OID</button>
      </div>`;
    box.__baseOid = baseOid;
    box.__instOid = instOid;
    box.__node = node;
  }

  async function initTree() {
    const tree = $("#tree");
    tree.innerHTML = "";
    await buildChildren("", tree);
    if (!state.module) {
      // Open the path to mib-2 so the global tree is useful on first paint.
      await autoExpand(["1", "1.3", "1.3.6", "1.3.6.1", "1.3.6.1.2", "1.3.6.1.2.1"]);
    } else {
      await autoExpandModule(2);
    }
  }

  async function autoExpand(path) {
    let scope = $("#tree");
    for (const oid of path) {
      const row = scope.querySelector(`.tree-node[data-oid="${oid}"]`);
      if (!row || !row.__toggle) return;
      await new Promise((resolve) => {
        const kids = row.parentElement.querySelector(".tree-children");
        if (kids.classList.contains("open")) return resolve();
        row.__toggle(true);
        const timer = setInterval(() => {
          if (kids.querySelector(".tree-node") || !kids.querySelector(".tree-loading")) {
            clearInterval(timer);
            resolve();
          }
        }, 40);
        setTimeout(() => { clearInterval(timer); resolve(); }, 1500);
      });
      scope = row.parentElement.querySelector(".tree-children");
    }
  }

  // autoExpandModule opens the first levels of a library so its structure is
  // visible right after switching modules.
  async function autoExpandModule(levels) {
    let scope = [$("#tree")];
    for (let depth = 0; depth < levels; depth++) {
      const next = [];
      for (const container of scope) {
        const rows = Array.from(container.children)
          .map((wrap) => wrap.querySelector(":scope > .tree-node"))
          .filter((row) => row && row.__hasChild && row.__toggle)
          .slice(0, 8);
        for (const row of rows) {
          const kids = row.parentElement.querySelector(".tree-children");
          if (!kids) continue;
          if (!kids.classList.contains("open")) {
            await new Promise((resolve) => {
              row.__toggle(true);
              const timer = setInterval(() => {
                if (kids.querySelector(".tree-node") || /没有可显示/.test(kids.textContent)) {
                  clearInterval(timer);
                  resolve();
                }
              }, 40);
              setTimeout(() => { clearInterval(timer); resolve(); }, 1200);
            });
          }
          next.push(kids);
        }
      }
      scope = next;
    }
  }

  /* ---------------- module selector ---------------- */

  async function refreshModuleSelect(modules) {
    const sel = $("#mib-lib");
    if (!sel) return;
    let list = modules;
    if (!list) {
      try {
        const data = await api("/api/mib/modules");
        list = data.modules || [];
      } catch (_) {
        list = [];
      }
    }
    const names = new Set(list.map((m) => m.name));
    if (state.module && !names.has(state.module)) state.module = "";
    sel.innerHTML = "";
    const total = list.reduce((n, m) => n + (m.nodes || 0), 0);
    const all = document.createElement("option");
    all.value = "";
    all.textContent = `全部模块（OID 总览）· ${total} 节点`;
    sel.appendChild(all);
    list.forEach((m) => {
      const opt = document.createElement("option");
      opt.value = m.name;
      opt.textContent = `${m.name} · ${m.nodes} 节点${m.builtin ? "" : "（导入）"}`;
      sel.appendChild(opt);
    });
    sel.value = state.module;
    $("#mib-search").placeholder = state.module ? `在 ${state.module} 内搜索` : "搜索名称 / OID";
  }

  async function switchModule(name) {
    state.module = name || "";
    state.treeCache.clear();
    state.selectedOid = null;
    hideNodeDetail();
    $("#mib-search").value = "";
    $("#mib-lib").value = state.module;
    $("#mib-search").placeholder = state.module ? `在 ${state.module} 内搜索` : "搜索名称 / OID";
    await initTree();
    setStatus(state.module ? `正在浏览 MIB 库：${state.module}` : "已切换为全部模块（OID 总览）");
    saveSession();
  }

  /* ---------------- search ---------------- */

  let searchTimer = null;
  async function doSearch() {
    const q = $("#mib-search").value.trim();
    const tree = $("#tree");
    if (!q) { await initTree(); return; }
    tree.innerHTML = '<div class="tree-loading">搜索中…</div>';
    try {
      const mod = state.module ? "&module=" + encodeURIComponent(state.module) : "";
      const data = await api("/api/mib/search?q=" + encodeURIComponent(q) + "&limit=120" + mod);
      tree.innerHTML = "";
      if (!data.results.length) {
        tree.innerHTML = `<div class="tree-loading">${state.module ? "该模块内" : ""}没有匹配项</div>`;
        return;
      }
      data.results.forEach((r) => {
        const wrap = document.createElement("div");
        const row = document.createElement("div");
        row.className = "tree-node";
        row.dataset.oid = r.oid;
        row.dataset.name = r.name;
        row.innerHTML = `<span class="twist leaf">▸</span>
          <span class="label">${escapeHtml(r.name || r.oid)}</span>
          <span class="badge">${KIND_LABEL[r.kind] || escapeHtml(shortOid(r.oid))}</span>`;
        row.title = `${r.oid}\n${r.syntax || ""}\n${r.module || ""}`;
        row.addEventListener("click", () => selectNode(row, { oid: r.oid, name: r.name, kind: r.kind }));
        row.addEventListener("dblclick", () => {
          $("#oids").value = queryOidFor(r, state.op);
          runQuery();
        });
        wrap.appendChild(row);
        tree.appendChild(wrap);
      });
      setStatus(`${state.module ? "在 " + state.module + " 内" : ""}搜索到 ${data.results.length} 个节点`);
    } catch (e) {
      tree.innerHTML = '<div class="tree-loading">搜索失败：' + escapeHtml(e.message) + "</div>";
    }
  }

  /* ---------------- query ---------------- */

  function updateOpUI() {
    const op = state.op;
    $$("#ops button").forEach((b) => b.classList.toggle("active", b.dataset.op === op));
    $("#maxrep-wrap").classList.toggle("hidden", op !== "getbulk");
    $("#maxrows-wrap").classList.toggle("hidden", !(op === "walk" || op === "subtree"));
    $("#set-editor").classList.toggle("hidden", op !== "set");
    $(".input-row").classList.toggle("hidden", op === "set");
    if (op === "set" && $("#set-rows").children.length === 0) addSetRow();
  }

  function makeVarRow(container, opts) {
    const row = document.createElement("div");
    row.className = "vb-row";
    const types = opts.types || ["auto", "integer", "string", "oid", "ip", "counter", "gauge", "timeticks", "counter64", "hex", "null"];
    row.innerHTML = `
      <input class="v-oid" placeholder="OID / 名称" spellcheck="false" value="${escapeHtml(opts.oid || "")}">
      <select class="v-type">${types.map((t) => `<option value="${t}"${t === (opts.type || "auto") ? " selected" : ""}>${t === "auto" ? "自动" : t}</option>`).join("")}</select>
      <input class="v-value" placeholder="${escapeHtml(opts.placeholder || "值")}" spellcheck="false" value="${escapeHtml(opts.value || "")}">
      <button class="del" title="删除">×</button>`;
    row.querySelector(".del").addEventListener("click", () => row.remove());
    container.appendChild(row);
    return row;
  }

  function addSetRow(oid, type, value) {
    makeVarRow($("#set-rows"), { oid: oid || "", type: type || "auto", value: value || "" });
  }

  function collectRows(container) {
    return Array.from(container.querySelectorAll(".vb-row")).map((r) => ({
      oid: r.querySelector(".v-oid").value.trim(),
      type: r.querySelector(".v-type").value,
      value: r.querySelector(".v-value").value,
    })).filter((v) => v.oid);
  }

  async function runQuery() {
    const op = state.op;
    let oids = [];
    let setVars = [];
    if (op === "set") {
      setVars = collectRows($("#set-rows"));
      if (!setVars.length) { setStatus("请至少填写一个变量绑定", "err"); return; }
    } else {
      oids = Array.from($("#oids").value.split(/[\n,;]+/)).map((s) => s.trim()).filter(Boolean);
      if (!oids.length) { setStatus("请输入 OID 或 MIB 名称", "err"); $("#oids").focus(); return; }
    }
    const cfg = config();
    const v3msg = v3Problem(cfg);
    if (v3msg) { setPill("失败", "err"); setStatus(v3msg, "err"); return; }
    $("#btn-run").disabled = true;
    setPill("请求中", "busy");
    setStatus(`${op.toUpperCase()} → ${$("#host").value}:${$("#port").value}`);
    try {
      const res = await api("/api/snmp", { config: cfg, op, oids, setVars });
      renderResult(res);
      if (res.error) {
        setPill("失败", "err");
        setStatus(res.error, "err");
      } else {
        setPill("完成", "ok");
        setStatus(`${op.toUpperCase()} 返回 ${res.count} 条，用时 ${res.elapsedMs} ms`, "ok");
      }
      setTimeout(() => { if (!state.trapRunning) setPill("就绪"); }, 2200);
    } catch (e) {
      setPill("失败", "err");
      setStatus(e.message, "err");
    } finally {
      $("#btn-run").disabled = false;
    }
  }

  function renderResult(res) {
    state.lastResult = res;
    state.results = res.vars || [];
    const tbody = $("#result tbody");
    tbody.innerHTML = "";
    const wrap = $("#result-wrap");
    const showEmpty = state.results.length === 0 && !res.error;
    wrap.classList.toggle("empty-state", showEmpty);
    $("#result-empty").classList.toggle("hidden", !showEmpty);
    if (res.error) {
      $("#result-meta").textContent = "错误";
      $("#result-meta").className = "err-text";
      wrap.classList.remove("empty-state");
      $("#result-empty").classList.remove("hidden");
      $("#result-empty").innerHTML = `<div class="empty-title err-text">${escapeHtml(res.error)}</div>`;
      scheduleSave();
      return;
    }
    $("#result-meta").className = "muted";
    $("#result-meta").textContent = `${res.count} 条 · ${res.elapsedMs} ms`;
    state.results.forEach((v, i) => {
      const tr = document.createElement("tr");
      const extra = v.extra ? `<span class="value-extra">${escapeHtml(v.extra)}</span>` : "";
      tr.innerHTML = `
        <td class="muted">${i + 1}</td>
        <td class="oid" title="${escapeHtml(v.oid)}">${escapeHtml(v.oid)}</td>
        <td class="name">${escapeHtml(v.name)}</td>
        <td class="type"><span class="tag">${escapeHtml(v.type)}</span></td>
        <td class="mono">${escapeHtml(v.value)}${extra}</td>`;
      tr.addEventListener("click", () => {
        navigator.clipboard && navigator.clipboard.writeText(v.oid);
        setStatus("已复制 " + v.oid);
      });
      tbody.appendChild(tr);
    });
    scheduleSave();
  }

  function download(name, text, mime) {
    const blob = new Blob([text], { type: mime || "text/plain;charset=utf-8" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = name;
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 2000);
  }

  function exportCsv() {
    if (!state.results.length) return;
    const rows = [["OID", "Name", "Type", "Value", "Extra"]];
    state.results.forEach((v) => rows.push([v.oid, v.name, v.type, v.value, v.extra || ""]));
    const csv = rows.map((r) => r.map((c) => `"${String(c).replace(/"/g, '""')}"`).join(",")).join("\r\n");
    download(`snmp-${Date.now()}.csv`, "\ufeff" + csv, "text/csv;charset=utf-8");
  }

  /* ---------------- notify ---------------- */

  function updateNotifyKind() {
    $$("#notify-kind button").forEach((b) => b.classList.toggle("active", b.dataset.kind === state.notifyKind));
    const v1 = state.notifyKind === "v1";
    $$(".v1-only").forEach((el) => el.classList.toggle("hidden", !v1));
    $("#notify-oid").closest(".field").classList.toggle("hidden", v1);
  }

  function notifyVars() {
    return collectRows($("#notify-rows"));
  }

  async function sendNotify() {
    const kind = state.notifyKind;
    const spec = {
      isInform: kind === "inform",
      notifyOid: kind === "v1" ? "" : $("#notify-oid").value.trim(),
      enterprise: $("#v1-enterprise").value.trim(),
      agentAddress: $("#v1-agent").value.trim(),
      genericTrap: parseInt($("#v1-generic").value, 10) || 0,
      specificTrap: parseInt($("#v1-specific").value, 10) || 0,
      uptime: 0,
      vars: notifyVars(),
    };
    if (kind !== "v1" && !spec.notifyOid) { setStatus("请填写通知 OID", "err"); return; }
    const cfg = config();
    const v3msg = v3Problem(cfg);
    if (v3msg) { $("#notify-meta").className = "err-text"; $("#notify-meta").textContent = v3msg; setStatus(v3msg, "err"); return; }
    $("#btn-notify").disabled = true;
    $("#notify-meta").textContent = "发送中…";
    try {
      cfg.port = 162;
      const res = await api("/api/notify", { config: cfg, spec });
      if (res.error) {
        $("#notify-meta").className = "err-text";
        $("#notify-meta").textContent = res.error;
        setStatus("发送失败：" + res.error, "err");
      } else {
        $("#notify-meta").className = "muted";
        $("#notify-meta").textContent = `已发送 · ${res.elapsedMs} ms${kind === "inform" ? " · 已收到确认" : ""}`;
        setStatus(`${kind === "inform" ? "Inform" : "Trap"} 已发往 ${cfg.host}:162`, "ok");
      }
    } catch (e) {
      $("#notify-meta").className = "err-text";
      $("#notify-meta").textContent = e.message;
    } finally {
      $("#btn-notify").disabled = false;
    }
  }

  /* ---------------- trap receiver ---------------- */

  function setTrapState(running, port, count) {
    state.trapRunning = !!running;
    if (running && port && document.activeElement !== $("#trap-port")) {
      $("#trap-port").value = port;
    }
    const pill = $("#trap-state");
    pill.textContent = running ? `监听中 :${port}` : "未监听";
    pill.className = "pill" + (running ? " ok" : "");
    $("#trap-count").textContent = count != null ? `共 ${count} 条` : "";
    if (!running) setPill("就绪"); else setPill("监听 :" + port, "ok");
  }

  function addUserRow(user, auth, authPass, priv, privPass) {
    const row = document.createElement("div");
    row.className = "vb-row user";
    const authOpts = ["SHA", "MD5", "SHA224", "SHA256", "SHA384", "SHA512", "NONE"];
    const privOpts = ["AES", "DES", "AES192", "AES256", "AES192C", "AES256C", "NONE"];
    row.innerHTML = `
      <input class="v-user" placeholder="用户名" value="${escapeHtml(user || "")}" spellcheck="false">
      <select class="v-auth">${authOpts.map((a) => `<option${a === (auth || "SHA") ? " selected" : ""}>${a}</option>`).join("")}</select>
      <input class="v-authpass" type="password" placeholder="认证密码" value="${escapeHtml(authPass || "")}">
      <select class="v-priv">${privOpts.map((p) => `<option${p === (priv || "AES") ? " selected" : ""}>${p}</option>`).join("")}</select>
      <input class="v-privpass" type="password" placeholder="加密密码" value="${escapeHtml(privPass || "")}">
      <button class="del" title="删除">×</button>`;
    row.querySelector(".del").addEventListener("click", () => row.remove());
    $("#user-rows").appendChild(row);
  }

  function collectUsers() {
    return Array.from($("#user-rows").querySelectorAll(".vb-row")).map((r) => ({
      user: r.querySelector(".v-user").value.trim(),
      auth: r.querySelector(".v-auth").value,
      authPass: r.querySelector(".v-authpass").value,
      priv: r.querySelector(".v-priv").value,
      privPass: r.querySelector(".v-privpass").value,
    })).filter((u) => u.user);
  }

  async function startReceiver() {
    try {
      const res = await api("/api/trap/start", {
        port: parseInt($("#trap-port").value, 10) || 162,
        tcp: $("#trap-tcp").checked,
        users: collectUsers(),
      });
      if (!res.ok) {
        setStatus(res.error, "err");
        $("#trap-state").className = "pill err";
        $("#trap-state").textContent = "启动失败";
        return;
      }
      setTrapState(true, res.port, res.count);
      setStatus(`Trap 监听已启动，UDP${$("#trap-tcp").checked ? "+TCP" : ""} 端口 ${res.port}`, "ok");
    } catch (e) {
      setStatus(e.message, "err");
    }
  }

  async function stopReceiver() {
    try {
      await api("/api/trap/stop", {});
      setTrapState(false, 0, state.seenEvents.size);
      setStatus("Trap 监听已停止");
    } catch (e) {
      setStatus(e.message, "err");
    }
  }

  function renderEvent(ev, prepend) {
    if (state.seenEvents.has(ev.id)) return;
    state.seenEvents.add(ev.id);
    state.events.unshift(ev);
    if (state.events.length > SESSION_MAX_EVENTS) state.events.length = SESSION_MAX_EVENTS;
    const box = $("#trap-events");
    const placeholder = box.querySelector(".empty");
    if (placeholder) placeholder.remove();

    const div = document.createElement("div");
    div.className = "event";
    const varsHtml = ev.vars && ev.vars.length
      ? `<table><thead><tr><th class="w-oid">OID</th><th>名称</th><th class="w-type">类型</th><th>值</th></tr></thead><tbody>
          ${ev.vars.map((v) => `<tr><td class="oid">${escapeHtml(v.oid)}</td><td>${escapeHtml(v.name)}</td>
            <td><span class="tag">${escapeHtml(v.type)}</span></td><td class="mono">${escapeHtml(v.value)}</td></tr>`).join("")}
        </tbody></table>`
      : '<div class="muted">无变量绑定</div>';

    div.innerHTML = `
      <div class="event-head">
        <span class="time">${escapeHtml(ev.received)}</span>
        <span class="src">${escapeHtml(ev.source)}</span>
        <span class="tag">${escapeHtml(ev.version)}</span>
        <span class="tag">${escapeHtml(ev.pduType)}</span>
        <span class="oid">${escapeHtml(ev.notifyName || ev.notifyOid || "")}</span>
        <span class="spacer"></span>
        <span class="muted">${ev.vars ? ev.vars.length : 0} 项</span>
      </div>
      <div class="event-body">
        <div class="muted" style="margin-bottom:6px">
          ${ev.notifyOid ? "通知 OID：" + escapeHtml(ev.notifyOid) : ""}
          ${ev.uptime ? " · 运行时间：" + escapeHtml(ev.uptime) : ""}
          ${ev.user ? " · 用户：" + escapeHtml(ev.user) : ""}
          ${ev.community ? " · community：" + escapeHtml(ev.community) : ""}
        </div>
        ${varsHtml}
      </div>`;
    div.querySelector(".event-head").addEventListener("click", () => div.classList.toggle("open"));
    if (prepend && box.firstChild) box.insertBefore(div, box.firstChild);
    else box.appendChild(div);
    scheduleSave();
  }

  // loadEvents pulls the events the running backend already holds. It returns
  // how many were rendered so init() can decide whether saved events apply.
  async function loadEvents() {
    try {
      const data = await api("/api/trap/events");
      const list = data.events || [];
      list.slice().reverse().forEach((ev) => renderEvent(ev, false));
      if (list.length) {
        $("#trap-events .empty") && $("#trap-events .empty").remove();
      }
      return list.length;
    } catch (_) {
      return 0;
    }
  }

  // restoreEvents replays events saved by the previous run. Saved ids get a
  // "saved-" prefix so they can never collide with fresh backend sequence ids.
  function restoreEvents(list) {
    if (!Array.isArray(list) || !list.length) return;
    list.slice().reverse().forEach((orig) => {
      if (!orig || typeof orig !== "object") return;
      renderEvent(Object.assign({}, orig, { id: "saved-" + orig.id }), false);
    });
    if (state.events.length) {
      const ph = $("#trap-events .empty");
      if (ph) ph.remove();
    }
    $("#trap-count").textContent = `共 ${state.events.length} 条`;
  }

  function connectStream() {
    if (!window.EventSource) return;
    const es = new EventSource("/api/trap/stream");
    es.onmessage = (msg) => {
      try {
        const ev = JSON.parse(msg.data);
        renderEvent(ev, true);
        $("#trap-count").textContent = `共 ${state.seenEvents.size} 条`;
        loadInfo();
      } catch (_) {}
    };
    es.onerror = () => { /* browser reconnects automatically */ };
  }

  // Keeps the local backend informed that this page is still open. When the
  // window or fallback browser tab is closed the heartbeat stops and the
  // background process exits by itself; minimized windows stay alive because
  // the event stream above also reports activity.
  function startHeartbeat() {
    const beat = () => {
      try {
        fetch("/api/ping", { method: "POST", keepalive: true }).catch(() => {});
      } catch (_) {}
    };
    beat();
    setInterval(beat, 3000);
    document.addEventListener("visibilitychange", () => {
      if (!document.hidden) beat();
    });
  }

  /* ---------------- MIB manager ---------------- */

  async function refreshModules() {
    try {
      const data = await api("/api/mib/modules");
      const modules = data.modules || [];
      const tbody = $("#mib-modules tbody");
      tbody.innerHTML = "";
      modules.forEach((m) => {
        const tr = document.createElement("tr");
        tr.dataset.module = m.name;
        tr.innerHTML = `<td class="mono">${escapeHtml(m.name)}</td>
          <td>${m.nodes}</td>
          <td><span class="tag">${m.builtin ? "内置" : "导入"}</span></td>
          <td class="muted">${(m.missing || []).map(escapeHtml).join("、") || "—"}</td>
          <td class="ops-cell">
            <button class="ghost" data-act="browse" title="在左侧浏览该模块节点">浏览</button><button class="ghost" data-act="export" title="导出该模块全部节点为 CSV">导出</button>
          </td>`;
        tbody.appendChild(tr);
      });
      await refreshModuleSelect(modules);
      const info = await api("/api/info");
      $("#mib-stats").textContent = `${info.modules} 个模块 · ${info.nodes} 个节点`;
    } catch (e) {
      setStatus("读取模块列表失败：" + e.message, "err");
    }
  }

  // exportModule downloads every node of one library with all fields.
  async function exportModule(name) {
    try {
      const data = await api("/api/mib/module?name=" + encodeURIComponent(name));
      const rows = [["模块", "OID", "名称", "节点类型", "宏", "语法", "基础类型", "访问", "状态", "单位", "默认值", "索引", "扩充", "描述"]];
      (data.nodes || []).forEach((n) => rows.push([
        n.module || name, n.oid, n.name, KIND_LABEL[n.kind] || n.kind || "", n.macro || "",
        n.syntax || "", n.baseType || "", n.access || "", n.status || "", n.units || "",
        n.defVal || "", (n.index || []).join(" "), (n.augments || []).join(" "), n.desc || "",
      ]));
      const csv = rows.map((r) => r.map((c) => `"${String(c).replace(/"/g, '""')}"`).join(",")).join("\r\n");
      download(`mib-${name}-${Date.now()}.csv`, "\ufeff" + csv, "text/csv;charset=utf-8");
      setStatus(`已导出 ${name} 的 ${data.count} 个节点`, "ok");
    } catch (e) {
      setStatus("导出模块失败：" + e.message, "err");
    }
  }

  // applyImportResult renders the outcome shared by the dialog and drag & drop paths.
  async function applyImportResult(res, attempted) {
    const results = res.results || [];
    const ok = results.filter((r) => !r.error).length;
    const bad = results.filter((r) => r.error);
    $("#mib-import-status").textContent =
      `导入 ${ok}/${attempted || results.length} 个文件 · 共 ${res.modules} 个模块 / ${res.nodes} 个节点` +
      (bad.length ? ` · ${bad.length} 个失败` : "");
    if (bad.length) {
      setStatus("部分文件无法解析：" + bad.map((b) => b.file + "（" + b.error + "）").join("；"), "err");
    } else {
      setStatus("MIB 导入完成", "ok");
    }
    state.treeCache.clear();
    state.selectedOid = null;
    hideNodeDetail();
    const imported = [];
    results.forEach((r) => (r.modules || []).forEach((m) => {
      if (m.name && imported.indexOf(m.name) < 0) imported.push(m.name);
    }));
    if (imported.length) state.module = imported[0];
    await refreshModules();
    await initTree();
    if (imported.length) setStatus(`MIB 导入完成，左侧已切换到 ${state.module}`, "ok");
  }

  async function importFiles(files) {
    if (!files.length) return;
    $("#mib-import-status").textContent = "读取文件…";
    const payload = [];
    for (const f of files) {
      try {
        const text = await f.text();
        payload.push({ name: f.name, content: text });
      } catch (e) {
        payload.push({ name: f.name, content: "" });
      }
    }
    try {
      const res = await api("/api/mib/import", { files: payload });
      await applyImportResult(res, payload.length);
    } catch (e) {
      $("#mib-import-status").textContent = "导入失败：" + e.message;
      setStatus("导入失败：" + e.message, "err");
    }
  }

  // pickMibFiles asks the local backend to open the native file dialog. WKWebView
  // never shows a panel for <input type="file">, so the dialog is driven natively
  // and the files are read on the local side. Platforms without a native dialog
  // answer { fallback: true } and we use the browser input instead.
  async function pickMibFiles() {
    $("#mib-import-status").textContent = "等待选择文件…";
    setStatus("正在打开文件选择框…");
    try {
      const res = await api("/api/mib/pick", {});
      if (res && res.fallback) {
        $("#mib-import-status").textContent = "";
        setStatus("就绪");
        $("#mib-file").click();
        return;
      }
      if (!res || res.cancelled) {
        $("#mib-import-status").textContent = "已取消";
        setStatus("就绪");
        return;
      }
      await applyImportResult(res, (res.picked || []).length);
    } catch (e) {
      $("#mib-import-status").textContent = "导入失败：" + e.message;
      setStatus("导入失败：" + e.message, "err");
    }
  }

  /* ---------------- SNMPv3 helpers ---------------- */

  // updateV3Fields disables credentials a lower security level does not use.
  function updateV3Fields() {
    const level = $("#v3-level").value;
    const auth = level === "authNoPriv" || level === "authPriv";
    const priv = level === "authPriv";
    ["#v3-auth", "#v3-authpass"].forEach((sel) => {
      const el = $(sel);
      el.disabled = !auth;
      el.closest(".field").classList.toggle("disabled", !auth);
    });
    ["#v3-priv", "#v3-privpass"].forEach((sel) => {
      const el = $(sel);
      el.disabled = !priv;
      el.closest(".field").classList.toggle("disabled", !priv);
    });
  }

  // v3Problem blocks obviously incomplete v3 credentials before a request.
  function v3Problem(cfg) {
    if (cfg.version !== "v3") return "";
    if (!cfg.user) return "SNMPv3 用户名不能为空：请点击右上角「v3 参数」填写用户名";
    if (cfg.securityLevel === "authNoPriv" || cfg.securityLevel === "authPriv") {
      if (!cfg.authPass) return "SNMPv3 认证密码为空：请点击右上角「v3 参数」填写认证密码";
    }
    if (cfg.securityLevel === "authPriv" && !cfg.privPass) {
      return "SNMPv3 加密密码为空：安全级别 authPriv 必须填写加密密码（或把安全级别改为 authNoPriv）";
    }
    return "";
  }

  // syncTopbar keeps the top-bar connection controls consistent with the
  // active tab and the SNMP version:
  //  - Trap 接收 does not use host/port/version/community/v3 -> whole group locked;
  //  - "v3 参数" is only clickable for v3; community is only editable for v1/v2c.
  function syncTopbar() {
    const recv = state.tab === "recv";
    const v3 = $("#version").value === "v3";
    const lock = (sel, on) => { const el = $(sel); if (el) el.disabled = on; };
    lock("#host", recv);
    lock("#port", recv);
    lock("#version", recv);
    lock("#community", recv || v3);
    lock("#btn-v3", recv || !v3);
    const conn = $(".conn");
    if (conn) conn.classList.toggle("locked", recv);
    const recvTip = "Trap 接收页不需要连接参数";
    $("#host").title = recv ? recvTip : "";
    $("#port").title = recv ? recvTip : "";
    $("#version").title = recv ? recvTip : "";
    $("#community").title = recv ? recvTip : v3 ? "SNMPv3 使用用户名与安全参数，不使用 community" : "";
    $("#btn-v3").title = recv ? recvTip : v3 ? "SNMPv3 用户与安全参数" : "仅 SNMPv3 版本可配置 v3 参数";
  }

  function syncVersionUI() {
    syncTopbar();
  }

  /* ---------------- events wiring ---------------- */

  function bind() {
    // 任何输入/点击后的短延迟快照，兜底覆盖所有表单编辑与增删行
    document.addEventListener("input", scheduleSave);
    document.addEventListener("change", scheduleSave);
    document.addEventListener("click", scheduleSave);
    window.addEventListener("beforeunload", saveSession);
    window.addEventListener("pagehide", saveSession);

    $("#tabs").addEventListener("click", (e) => {
      const b = e.target.closest("button[data-tab]");
      if (b) switchTab(b.dataset.tab);
    });

    $("#ops").addEventListener("click", (e) => {
      const b = e.target.closest("button[data-op]");
      if (!b) return;
      state.op = b.dataset.op;
      updateOpUI();
    });

    $("#btn-run").addEventListener("click", runQuery);
    $("#oids").addEventListener("keydown", (e) => {
      if ((e.metaKey || e.ctrlKey) && e.key === "Enter") runQuery();
    });
    $("#btn-add-set").addEventListener("click", () => addSetRow());

    $("#btn-copy").addEventListener("click", () => {
      if (!state.results.length) return;
      navigator.clipboard.writeText(state.results.map((v) => v.oid).join("\n"));
      setStatus("已复制全部 OID");
    });
    $("#btn-csv").addEventListener("click", exportCsv);
    $("#btn-json").addEventListener("click", () => {
      if (!state.results.length) return;
      download(`snmp-${Date.now()}.json`, JSON.stringify(state.results, null, 2), "application/json");
    });

    $("#btn-search").addEventListener("click", doSearch);
    $("#mib-search").addEventListener("keydown", (e) => {
      clearTimeout(searchTimer);
      if (e.key === "Enter") doSearch();
      else if (e.key === "Escape") { $("#mib-search").value = ""; initTree(); }
    });
    $("#mib-search").addEventListener("input", () => {
      clearTimeout(searchTimer);
      searchTimer = setTimeout(() => {
        if ($("#mib-search").value.trim().length >= 2) doSearch();
      }, 320);
    });

    $("#version").addEventListener("change", () => {
      syncVersionUI();
      if ($("#version").value === "v3") {
        setStatus("已切换到 SNMPv3，请在“v3 参数”中填写用户凭据（协议需与设备一致）");
      } else if (!state.trapRunning) setPill("就绪");
    });

    $("#btn-v3").addEventListener("click", () => {
      if ($("#version").value !== "v3") return;
      const dlg = $("#v3-dialog");
      dlg.returnValue = "";
      updateV3Fields();
      dlg.showModal();
    });
    $("#v3-level").addEventListener("change", updateV3Fields);
    $("#v3-cancel").addEventListener("click", () => $("#v3-dialog").close("cancel"));
    // 只有点「保存」才落盘，取消或 Esc 不保存编辑中的参数。
    $("#v3-dialog").addEventListener("close", () => {
      if ($("#v3-dialog").returnValue === "ok") savePrefs();
    });
    PREF_KEYS.filter((id) => id.indexOf("v3-") !== 0).forEach((id) => {
      const el = document.getElementById(id);
      if (el) el.addEventListener("change", savePrefs);
    });

    $("#mib-lib").addEventListener("change", () => switchModule($("#mib-lib").value));
    $("#node-detail").addEventListener("click", (e) => {
      const btn = e.target.closest("button[data-act]");
      if (!btn) return;
      const box = $("#node-detail");
      const act = btn.dataset.act;
      if (act === "close") { hideNodeDetail(); return; }
      if (act === "fill" || act === "run") {
        const walkLike = state.op === "walk" || state.op === "subtree" || state.op === "getnext" || state.op === "bulkwalk";
        const oid = walkLike ? (box.__baseOid || box.__instOid) : box.__instOid;
        $("#oids").value = oid || "";
        if (act === "run") { runQuery(); }
        else { $("#oids").focus(); setStatus(`已填入 ${oid}`, "ok"); }
        return;
      }
      if (act === "copy") {
        const oid = box.__instOid || box.__baseOid || "";
        navigator.clipboard && navigator.clipboard.writeText(oid);
        setStatus("已复制 " + oid, "ok");
      }
    });
    $("#mib-modules tbody").addEventListener("click", async (e) => {
      const btn = e.target.closest("button[data-act]");
      if (!btn) return;
      const tr = btn.closest("tr");
      const name = tr && tr.dataset.module;
      if (!name) return;
      if (btn.dataset.act === "browse") await switchModule(name);
      else if (btn.dataset.act === "export") await exportModule(name);
    });

    $("#notify-kind").addEventListener("click", (e) => {
      const b = e.target.closest("button[data-kind]");
      if (!b) return;
      state.notifyKind = b.dataset.kind;
      updateNotifyKind();
    });
    $("#btn-add-notify").addEventListener("click", () => {
      makeVarRow($("#notify-rows"), { oid: "1.3.6.1.2.1.1.1.0", type: "string", value: "test" });
    });
    $("#btn-notify").addEventListener("click", sendNotify);

    $("#btn-trap-start").addEventListener("click", startReceiver);
    $("#btn-trap-stop").addEventListener("click", stopReceiver);
    $("#btn-trap-clear").addEventListener("click", async () => {
      await api("/api/trap/clear", {});
      state.seenEvents.clear();
      state.events = [];
      $("#trap-events").innerHTML = '<div class="empty">监听后收到的 Trap / Inform 会显示在这里</div>';
      $("#trap-count").textContent = "";
      saveSession();
    });
    $("#btn-add-user").addEventListener("click", () => addUserRow("", "SHA", "", "AES", ""));
    $("#btn-quit") && $("#btn-quit").addEventListener("click", async () => {
      if (!confirm("退出 SNMP Tool？")) return;
      await flushState();
      try { await api("/api/quit", {}); } catch (_) {}
      window.close();
      document.body.innerHTML = '<div style="padding:48px;text-align:center;color:#6b7480">应用已退出，可关闭此窗口。</div>';
    });

    // 点击顶栏版本徽标或状态栏版本号打开「关于 / 历次更新 / 免责声明」
    const openAbout = () => {
      const dlg = $("#about-dialog");
      if (dlg && !dlg.open) dlg.showModal();
    };
    $("#brand-ver") && $("#brand-ver").addEventListener("click", openAbout);
    $("#status-version") && $("#status-version").addEventListener("click", openAbout);
    $("#about-close") && $("#about-close").addEventListener("click", () => $("#about-dialog").close());

    $("#btn-mib-import").addEventListener("click", pickMibFiles);
    $("#mib-file").addEventListener("change", (e) => {
      importFiles(Array.from(e.target.files || []));
      e.target.value = "";
    });
    $("#btn-mib-reset").addEventListener("click", async () => {
      if (!confirm("将清空所有导入的 MIB，仅保留内置模块。确定继续？")) return;
      const res = await api("/api/mib/reset", {});
      state.treeCache.clear();
      state.module = "";
      state.selectedOid = null;
      hideNodeDetail();
      $("#mib-search").value = "";
      await refreshModules();
      await initTree();
      $("#mib-import-status").textContent = `已恢复内置库 · ${res.modules} 个模块`;
      setStatus("MIB 库已重置", "ok");
    });

    // drag & drop MIB files onto the MIB panel
    const panel = $("#tab-mib");
    panel.addEventListener("dragover", (e) => { e.preventDefault(); });
    panel.addEventListener("drop", (e) => {
      e.preventDefault();
      if (e.dataTransfer && e.dataTransfer.files.length) importFiles(Array.from(e.dataTransfer.files));
    });
  }

  async function init() {
    bind();
    await loadRemoteState();
    loadPrefs();
    const sess = loadSession();
    state.tab = ["query", "send", "recv", "mib"].indexOf(sess.tab) >= 0 ? sess.tab : "query";
    applyTabClasses(state.tab);
    restoreSessionFields(sess);
    syncVersionUI();
    updateOpUI();
    updateNotifyKind();
    if ($("#set-rows").children.length === 0) addSetRow();
    if ($("#notify-rows").children.length === 0) {
      makeVarRow($("#notify-rows"), { oid: "1.3.6.1.2.1.1.1.0", type: "string", value: "device-name" });
    }
    await loadInfo();
    await refreshModuleSelect();
    await initTree();
    if (typeof sess.search === "string" && sess.search) {
      $("#mib-search").value = sess.search;
      await doSearch();
    }
    if (sess.selectedOid) await restoreNodeSelection(sess.selectedOid);
    if (sess.results && ((sess.results.vars && sess.results.vars.length) || sess.results.error)) {
      renderResult(sess.results);
    }
    startHeartbeat();
    connectStream();
    const srvCount = await loadEvents();
    if (!srvCount && sess.events) restoreEvents(sess.events);
    await applyUrlParams();
    const running = $("#trap-state").textContent.includes("监听中");
    if (running) {
      const st = await api("/api/trap/status").catch(() => null);
      if (st) setTrapState(st.running, st.port, st.count);
    }
    saveSession();
  }

  // restoreNodeSelection re-opens the detail panel for the node selected in the
  // previous session without touching the restored OID input or search state.
  async function restoreNodeSelection(oid) {
    if (!oid) return;
    state.selectedOid = oid;
    const row = document.querySelector(`#tree .tree-node[data-oid="${CSS.escape(oid)}"]`);
    if (row) {
      $$(".tree-node.selected").forEach((r) => r.classList.remove("selected"));
      row.classList.add("selected");
    }
    await loadNodeDetail(oid);
  }

  // focusNodeByOid selects a node in the sidebar when its row is rendered, and
  // otherwise fills the query box and opens its detail panel directly.
  async function focusNodeByOid(oid) {
    if (!oid) return;
    const row = document.querySelector(`#tree .tree-node[data-oid="${CSS.escape(oid)}"]`);
    if (row && row.__node) {
      selectNode(row, row.__node);
      return;
    }
    $("#oids").value = oid;
    state.selectedOid = oid;
    await loadNodeDetail(oid);
  }

  // Deep links: ?tab=query|send|recv|mib, ?module=NAME, ?oid=1.3.6... and
  // ?demo=1 (render sample rows without a reachable agent).
  async function applyUrlParams() {
    const params = new URLSearchParams(location.search);
    const tab = params.get("tab");
    if (tab && document.getElementById("tab-" + tab)) switchTab(tab);
    const mod = params.get("module");
    if (mod) {
      state.module = mod;
      $("#mib-lib").value = mod;
      state.treeCache.clear();
      await initTree();
      $("#mib-search").placeholder = `在 ${mod} 内搜索`;
    }
    const oid = params.get("oid");
    if (oid) await focusNodeByOid(oid);
    if (params.get("demo") === "1") {
      renderResult({
        count: 4,
        elapsedMs: 23,
        vars: [
          { oid: "1.3.6.1.2.1.1.1.0", name: "sysDescr.0", type: "STRING", value: "Cisco IOS Software, C2960S Software (C2960S-UNIVERSALK9-M), Version 15.2(2)E9" },
          { oid: "1.3.6.1.2.1.1.3.0", name: "sysUpTime.0", type: "Timeticks", value: "1847362915", extra: "213d 19h 9m" },
          { oid: "1.3.6.1.2.1.2.2.1.6.10101", name: "ifPhysAddress.10101", type: "STRING", value: "6c:41:6a:2f:11:04" },
          { oid: "1.3.6.1.2.1.31.1.1.1.1.10101", name: "ifName.10101", type: "STRING", value: "GigabitEthernet1/0/1" },
        ],
      });
    }
  }

  document.addEventListener("DOMContentLoaded", init);
})();
