/* anneal PWA — a thin phone client for the anneald wire protocol (v1).
 *
 * Speaks docs/PROTOCOL.md directly: one WebSocket, JSON-RPC requests,
 * raw bus events. No build step, no dependencies. The token is the
 * anneald hello token; it lives only in this device's localStorage.
 *
 * Served from https://<host>/app/ behind Caddy, which terminates TLS and
 * upgrades the WebSocket to anneald on the LAN.
 */
"use strict";

/* ---------- config ---------- */

const LS = "anneal-pwa";
const cfg = Object.assign(
  { url: "", token: "", ttsAuto: false },
  JSON.parse(localStorage.getItem(LS) || "{}")
);
function saveCfg() { localStorage.setItem(LS, JSON.stringify(cfg)); }

function defaultURL() {
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  return proto + "//" + location.host + "/ws";
}

/* ---------- dom ---------- */

const $ = (id) => document.getElementById(id);
const chat = $("chat"), input = $("input"), banner = $("banner");

function el(tag, cls, text) {
  const n = document.createElement(tag);
  if (cls) n.className = cls;
  if (text !== undefined) n.textContent = text;
  return n;
}

let stickBottom = true;
chat.addEventListener("scroll", () => {
  stickBottom = chat.scrollHeight - chat.scrollTop - chat.clientHeight < 60;
});
function scrollDown() { if (stickBottom) chat.scrollTop = chat.scrollHeight; }

function addMsg(cls, text) {
  const n = el("div", "msg " + cls, text);
  chat.appendChild(n);
  scrollDown();
  return n;
}
function addSys(text) { return addMsg("sys", text); }

function showBanner(text) { banner.textContent = text; banner.hidden = !text; }

/* ---------- status bar ---------- */

const st = {
  conn: $("st-conn"), busy: $("st-busy"), ctx: $("st-ctx"), provider: $("st-provider"),
  dot: $("conn-dot"), mode: $("mode-badge"), title: $("session-title"),
};
function setConn(state, label) {
  st.dot.className = "dot " + state;
  st.conn.textContent = label;
}

/* ---------- websocket + rpc ---------- */

let ws = null, rpcId = 0, helloed = false;
const pending = new Map();          // rpc id -> {resolve, reject, timer}
let reconnectDelay = 1000, reconnectTimer = null, closedByUser = false;

function connect() {
  clearTimeout(reconnectTimer);
  const url = cfg.url || defaultURL();
  setConn("wait", "connecting…");
  let sock;
  try { sock = new WebSocket(url); } catch (e) { scheduleReconnect(); return; }
  ws = sock;

  sock.onopen = () => {
    helloed = false;
    sock.send(JSON.stringify({
      type: "hello", proto: 1, token: cfg.token, client: "anneal-pwa/0.1",
    }));
  };

  sock.onmessage = (ev) => {
    let m;
    try { m = JSON.parse(ev.data); } catch { return; }
    if (m.type === "hello.ack") {
      helloed = true;
      reconnectDelay = 1000;
      setConn("on", "connected");
      showBanner("");
      rpc("server.info", {}).then((info) => {
        if (info && info.mode) setMode(info.mode);
        refreshBusy();
      }).catch(() => {});
      return;
    }
    if (m.type === "hello.reject") {
      setConn("off", "rejected");
      showBanner("anneald rejected the connection: " + (m.error || "unknown reason") +
        " — check the token in settings.");
      closedByUser = true;               // a wrong token will not fix itself
      openSettings();
      return;
    }
    if (m.jsonrpc !== undefined) {       // RPC reply
      const p = pending.get(m.id);
      if (p) {
        clearTimeout(p.timer);
        pending.delete(m.id);
        if (m.error) p.reject(new Error(m.error.message || "rpc error"));
        else p.resolve(m.result);
      }
      return;
    }
    if (m.type) handleEvent(m);          // bus event
  };

  sock.onclose = () => {
    helloed = false;
    pending.forEach((p) => { clearTimeout(p.timer); p.reject(new Error("closed")); });
    pending.clear();
    if (!closedByUser) {
      setConn("off", "disconnected");
      scheduleReconnect();
    }
  };
  sock.onerror = () => { /* onclose follows */ };
}

function scheduleReconnect() {
  setConn("off", "disconnected");
  clearTimeout(reconnectTimer);
  reconnectTimer = setTimeout(connect, reconnectDelay);
  reconnectDelay = Math.min(reconnectDelay * 2, 30000);
}

function rpc(method, params) {
  return new Promise((resolve, reject) => {
    if (!ws || ws.readyState !== WebSocket.OPEN) return reject(new Error("not connected"));
    const id = String(++rpcId);
    const timer = setTimeout(() => { pending.delete(id); reject(new Error("timeout")); }, 20000);
    pending.set(id, { resolve, reject, timer });
    ws.send(JSON.stringify({ jsonrpc: "2.0", id, method, params: params || {} }));
  });
}

/* ---------- chat state ---------- */

const runs = new Map();        // run id -> {bubble, text, think}
const perms = new Map();       // perm id -> card element
const toolRows = new Map();    // tool id -> element
let lastUserText = null;       // optimistic-bubble dedupe (see send())
let busy = false;

function setMode(mode) {
  st.mode.hidden = !mode;
  st.mode.textContent = mode === "plan" ? "plan" : mode === "build" ? "build" : (mode || "");
}

function setBusy(b) {
  busy = b;
  $("btn-stop").hidden = !b;
  st.busy.textContent = b ? "running…" : "";
}

function refreshBusy() {
  rpc("run.status", {}).then((s) => {
    if (s) { setBusy(!!s.busy); if (s.mode) setMode(s.mode); }
  }).catch(() => {});
}

/* ---------- event handling ---------- */

function handleEvent(e) {
  switch (e.type) {
    /* -- sessions -- */
    case "session.opened": {
      chat.textContent = "";
      runs.clear(); toolRows.clear();
      st.title.textContent = e.title || "session";
      for (const b of e.blocks || []) renderBlock(b);
      scrollDown();
      break;
    }

    /* -- runs -- */
    case "run.started": {
      const run = e.run;
      if (typeof lastUserText === "string" && e.text === lastUserText) {
        lastUserText = null;                       // already shown optimistically
      } else if (e.text) {
        addMsg("user", e.text);
      }
      const r = { bubble: null, text: "" };
      runs.set(run, r);
      setBusy(true);
      break;
    }
    case "text.delta": {
      const r = runs.get(e.run) || (runs.set(e.run, { bubble: null, text: "" }), runs.get(e.run));
      r.text += e.text || "";
      if (!r.bubble) r.bubble = addMsg("bot", "");
      r.bubble.textContent = r.text;
      scrollDown();
      break;
    }
    case "thinking.delta": {
      const r = runs.get(e.run) || {};
      if (!r.think) {
        r.think = el("div", "think");
        r.think.appendChild(el("span", null, "thinking… "));
        const body = el("div", "body");
        r.think.appendChild(body);
        r.thinkBody = body;
        chat.appendChild(r.think);
      }
      r.thinkBody.textContent = (r.thinkBody.textContent + (e.text || "")).slice(-4000);
      scrollDown();
      break;
    }
    case "message.final": {
      const r = runs.get(e.run) || {};
      if (r.think) { r.think.remove(); r.think = null; }
      const text = e.text || r.text || "";
      if (r.bubble) r.bubble.textContent = text;
      else if (text) addMsg("bot", text);
      if (text && cfg.ttsAuto) speak(text);
      scrollDown();
      break;
    }
    case "tool.start": {
      const t = el("div", "tool");
      t.appendChild(el("span", null, "⚙ "));
      t.appendChild(el("span", "name", e.name || "?"));
      const inp = el("span", "input", String(e.input ?? "").slice(0, 300));
      t.appendChild(inp);
      const prev = el("div", "preview");
      t.appendChild(prev);
      t.addEventListener("click", () => t.classList.toggle("open"));
      chat.appendChild(t);
      toolRows.set(e.id, { el: t, prev });
      scrollDown();
      break;
    }
    case "tool.result": {
      const row = toolRows.get(e.id);
      if (row) {
        const mark = e.error ? el("span", "bad", " ✖") : el("span", "ok", " ✔");
        row.el.insertBefore(mark, row.el.children[1]);
        row.prev.textContent = String(e.preview ?? "").slice(0, 2000);
      }
      scrollDown();
      break;
    }
    case "run.finished": {
      const r = runs.get(e.run);
      if (r) {
        if (r.think) r.think.remove();
        if (!r.bubble && e.text) addMsg("bot", e.text);
        runs.delete(e.run);
      }
      setBusy(false);
      const usage = e.usage || {};
      const bits = [];
      if (usage.tin !== undefined) bits.push("in " + usage.tin);
      if (usage.tout !== undefined) bits.push("out " + usage.tout);
      if (e.ctx_pct !== undefined) bits.push("ctx " + e.ctx_pct + "%");
      st.ctx.textContent = bits.join(" · ");
      if (!e.ok) {
        const oc = e.outcome || {};
        addMsg("err", "run " + (e.stopped ? "stopped" : "failed") +
          (e.error ? ": " + e.error : "") +
          (oc.summary ? "\n" + oc.summary : ""));
      }
      break;
    }
    case "run.busy": setBusy(true); break;
    case "run.stopping": addSys("stopping (" + (e.mode || "soft") + ")…"); break;

    /* -- approvals -- */
    case "perm.request": renderPerm(e); break;
    case "perm.resolved": {
      const card = perms.get(e.id);
      if (card) { card.remove(); perms.delete(e.id); }
      break;
    }

    /* -- queue -- */
    case "queue.state": renderQueue(e.items || [], e.paused, e.reason); break;
    case "input.queued":
      addSys("queued: " + String(e.text ?? "").slice(0, 80));
      rpc("queue.list", {}).then((q) => renderQueue(q.items || [], q.paused, q.reason)).catch(() => {});
      break;
    case "input.dequeued": addSys("started"); break;
    case "input.cancelled": addSys("cancelled"); break;
    case "input.failed": addSys("rejected: " + String(e.error ?? e.reason ?? "")); break;

    /* -- server -- */
    case "mode.changed": setMode(e.mode); break;
    case "provider.state": {
      const h = e.health || {};
      const s = h.state || "";
      st.provider.textContent = s && s !== "online" ? "model: " + s : "";
      if (s === "unreachable" || s === "wrong_service") {
        showBanner("model server " + s + (h.error ? ": " + h.error : ""));
      } else if (s === "online") {
        showBanner("");
      }
      break;
    }
    case "server.shutting_down":
      showBanner("anneal is shutting down (" + (e.reason || "") + "), " +
        (e.eta_s || "?") + "s — reconnecting is pointless until it is back.");
      break;
    case "turn.budget":
      addSys("turn budget " + (e.pct ?? "") + "%");
      break;

    default: /* unknown events are ignored by design */ break;
  }
}

function renderBlock(b) {
  switch (b.kind) {
    case "user": addMsg("user", b.text || ""); break;
    case "assistant": addMsg("bot", b.text || ""); break;
    case "tool": {
      const t = el("div", "tool");
      t.appendChild(el("span", null, "⚙ "));
      t.appendChild(el("span", "name", b.name || "?"));
      t.appendChild(el("span", "input", String(b.input ?? "").slice(0, 300)));
      chat.appendChild(t);
      break;
    }
    case "toolres": {
      const t = el("div", "tool");
      t.appendChild(el("span", b.error ? "bad" : "ok", b.error ? " ✖ " : " ✔ "));
      t.appendChild(el("span", "input", String(b.text ?? "").slice(0, 300)));
      chat.appendChild(t);
      break;
    }
    default: break;
  }
}

function renderPerm(e) {
  if (perms.has(e.id)) return;
  const card = el("div", "perm");
  const head = "Approval needed" + (e.job_name ? " (" + e.job_name + ")" : "");
  card.appendChild(el("h4", null, head));
  card.appendChild(el("div", "what", e.message || ""));
  const res = e.resources || [];
  if (res.length) {
    card.appendChild(el("div", "res", res.map((r) =>
      typeof r === "string" ? r : (r.action || "") + " " + (r.resource || r.pattern || JSON.stringify(r))
    ).join("\n")));
  }
  if (e.input) card.appendChild(el("div", "input", String(e.input).slice(0, 4000)));
  const btns = el("div", "buttons");
  const mk = (label, action, cls) => {
    const b = el("button", cls, label);
    b.addEventListener("click", () => {
      rpc("perm.respond", { id: e.id, action }).catch((err) =>
        addSys("approval failed: " + err.message));
    });
    btns.appendChild(b);
  };
  mk("once", "once", "allow");
  mk("session", "allow_session", "allow");
  mk("always", "always", "allow");
  mk("reject", "reject", "deny");
  card.appendChild(btns);
  chat.appendChild(card);
  perms.set(e.id, card);
  scrollDown();
}

function renderQueue(items, paused, reason) {
  const tray = $("queue-tray");
  tray.textContent = "";
  if (!items.length && !paused) { tray.hidden = true; return; }
  tray.hidden = false;
  if (paused) tray.appendChild(el("div", "q", "⏸ queue paused" + (reason ? ": " + reason : "")));
  for (const it of items) {
    tray.appendChild(el("div", "q", "▸ " + String(it.text ?? "").slice(0, 90)));
  }
}

/* ---------- composer ---------- */

function send() {
  const text = input.value.trim();
  if (!text) return;
  if (!ws || ws.readyState !== WebSocket.OPEN) { addSys("not connected"); return; }
  input.value = "";
  autosize();
  addMsg("user", text);
  lastUserText = text;
  rpc("agent.send", { text, queue: true, ref: "pwa" }).catch((err) => {
    addSys("send failed: " + err.message);
  });
}

$("btn-send").addEventListener("click", send);
input.addEventListener("keydown", (ev) => {
  if (ev.key === "Enter" && !ev.shiftKey && !isComposing) {
    ev.preventDefault();
    send();
  }
});
input.addEventListener("input", autosize);
function autosize() {
  input.style.height = "auto";
  input.style.height = Math.min(input.scrollHeight, 128) + "px";
}

$("btn-stop").addEventListener("click", () => {
  rpc("agent.interrupt", {}).catch((err) => addSys("stop failed: " + err.message));
  addSys("stop requested");
});

/* ---------- voice ---------- */

const SR = window.SpeechRecognition || window.webkitSpeechRecognition;
let recog = null, listening = false, isComposing = false;

if (SR) {
  $("btn-mic").hidden = false;
  $("btn-mic").addEventListener("click", toggleMic);
}

function toggleMic() {
  if (listening) { stopMic(); return; }
  recog = new SR();
  recog.lang = navigator.language || "en-US";
  recog.interimResults = true;
  recog.continuous = false;
  const base = input.value;
  recog.onresult = (ev) => {
    let interim = "", final = "";
    for (let i = ev.resultIndex; i < ev.results.length; i++) {
      const r = ev.results[i];
      if (r.isFinal) final += r[0].transcript; else interim += r[0].transcript;
    }
    isComposing = !!interim;
    input.value = (base ? base + " " : "") + final + interim;
    autosize();
  };
  recog.onend = () => { listening = false; isComposing = false; $("btn-mic").textContent = "🎙"; };
  recog.onerror = () => { listening = false; isComposing = false; $("btn-mic").textContent = "🎙"; };
  try {
    recog.start();
    listening = true;
    $("btn-mic").textContent = "⏹";
  } catch { /* already started */ }
}
function stopMic() { if (recog) { try { recog.stop(); } catch {} } }

function speak(text) {
  if (!("speechSynthesis" in window) || !text) return;
  // Code fences and long tool-ish output read badly; keep it short.
  const clean = String(text)
    .replace(/```[\s\S]*?```/g, " (code block) ")
    .replace(/`([^`]+)`/g, "$1")
    .slice(0, 2000);
  const u = new SpeechSynthesisUtterance(clean);
  u.rate = 1.05;
  speechSynthesis.speak(u);
}

/* ---------- sessions ---------- */

$("btn-sessions").addEventListener("click", async () => {
  const dlg = $("dlg-sessions");
  const list = $("session-list");
  list.textContent = "";
  dlg.showModal();
  try {
    const sessions = await rpc("sessions.list", {});
    for (const s of (sessions || []).slice(0, 30)) {
      const d = el("div", "sess");
      d.appendChild(el("div", null, s.title || s.id));
      d.appendChild(el("div", "sub",
        (s.origin || "") + " · " + (s.events ?? "?") + " events" +
        (s.updated ? " · " + new Date(s.updated * 1000).toLocaleString() : "")));
      d.addEventListener("click", () => {
        dlg.close();
        rpc("sessions.open", { id: s.id }).catch((err) => addSys("open failed: " + err.message));
      });
      list.appendChild(d);
    }
    if (!(sessions || []).length) list.appendChild(el("div", "sess", "no sessions"));
  } catch (err) {
    list.appendChild(el("div", "sess", "failed: " + err.message));
  }
});

$("sess-new").addEventListener("click", () => {
  rpc("sessions.new", {}).catch((err) => addSys("new session failed: " + err.message));
  $("dlg-sessions").close();
});
$("sess-close").addEventListener("click", () => $("dlg-sessions").close());

/* ---------- settings ---------- */

function openSettings() {
  $("set-url").value = cfg.url || "";
  $("set-token").value = cfg.token || "";
  $("set-tts-auto").checked = !!cfg.ttsAuto;
  $("dlg-settings").showModal();
}
let cfgBefore = null;
$("btn-settings").addEventListener("click", () => {
  cfgBefore = Object.assign({}, cfg);
  openSettings();
});
$("dlg-settings").addEventListener("close", () => {
  if ($("dlg-settings").returnValue === "cancel" && cfgBefore) {
    Object.assign(cfg, cfgBefore);          // discard edits on Cancel
    return;
  }
  cfg.url = $("set-url").value.trim();
  cfg.token = $("set-token").value.trim();
  cfg.ttsAuto = $("set-tts-auto").checked;
  saveCfg();
});
$("set-save").addEventListener("click", () => {
  // The dialog's close handler above persists; reconnect with the new values.
  setTimeout(() => {
    closedByUser = false;
    reconnectDelay = 1000;
    if (ws) { try { ws.close(); } catch {} }
    connect();
  }, 0);
});

/* ---------- boot ---------- */

if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("sw.js").catch(() => {});
}

window.addEventListener("online", () => {
  if (!ws || ws.readyState > WebSocket.OPEN) { closedByUser = false; connect(); }
});

if (!cfg.token) {
  showBanner("No token yet — enter the anneald hello token, then Save & reconnect.");
  openSettings();
} else {
  connect();
}