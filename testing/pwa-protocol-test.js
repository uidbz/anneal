// Protocol conformance test for the anneal PWA: exercises the exact frame
// shapes assets/pwa/app.js uses against a live anneald.
// Usage: node pwa-protocol-test.js [ws-url] [token]
const url = process.argv[2] || "ws://127.0.0.1:7777/ws";
const token = process.argv[3] || process.env.ANNEAL_AUTH_TOKEN || "";

const ws = new WebSocket(url);
let rpcId = 0;
const pending = new Map();
const seen = [];
const t0 = Date.now();
const log = (...a) => console.log(`[${((Date.now() - t0) / 1000).toFixed(1)}s]`, ...a);

function rpc(method, params) {
  return new Promise((resolve, reject) => {
    const id = String(++rpcId);
    const timer = setTimeout(() => { pending.delete(id); reject(new Error("rpc timeout: " + method)); }, 20000);
    pending.set(id, { resolve, reject, timer });
    ws.send(JSON.stringify({ jsonrpc: "2.0", id, method, params: params || {} }));
  });
}

const deadline = setTimeout(() => { log("DEADLINE — exiting"); process.exit(failures ? 1 : 0); }, 240000);
let failures = 0;
const check = (name, ok, extra) => {
  console.log(`${ok ? "PASS" : "FAIL"}  ${name}${extra ? "  " + extra : ""}`);
  if (!ok) failures++;
};

ws.onopen = () => {
  log("open, sending hello");
  ws.send(JSON.stringify({ type: "hello", proto: 1, token, client: "pwa-protocol-test/0.1" }));
};

ws.onmessage = async (ev) => {
  let m;
  try { m = JSON.parse(typeof ev.data === "string" ? ev.data : ev.data.toString()); } catch { return; }

  if (m.type === "hello.ack") {
    log("hello.ack", JSON.stringify(m));
    check("hello.ack received", true, "server=" + m.server);
    try {
      const info = await rpc("server.info", {});
      log("server.info:", JSON.stringify(info));
      check("server.info", info && typeof info.version === "string");
      const rs = await rpc("run.status", {});
      log("run.status:", JSON.stringify(rs));
      check("run.status", rs && typeof rs.busy === "boolean");
      const sess = await rpc("sessions.list", {});
      log("sessions.list:", Array.isArray(sess) ? sess.length + " sessions" : JSON.stringify(sess));
      check("sessions.list", Array.isArray(sess));
      if (rs && rs.busy) log("server busy — send will queue");
      log("sending agent.send");
      const sent = await rpc("agent.send", {
        text: "Reply with exactly: PWA-PROTOCOL-OK",
        queue: true,
        ref: "pwa-test",
      });
      log("agent.send result:", JSON.stringify(sent));
      check("agent.send accepted", sent && (sent.ok === true || sent.id !== undefined), JSON.stringify(sent));
    } catch (e) {
      check("rpc round-trips", false, e.message);
    }
    return;
  }

  if (m.type === "hello.reject") {
    check("hello accepted", false, m.error);
    process.exit(1);
  }

  if (m.jsonrpc !== undefined) {
    const p = pending.get(m.id);
    if (p) { clearTimeout(p.timer); pending.delete(m.id); m.error ? p.reject(new Error(JSON.stringify(m.error))) : p.resolve(m.result); }
    return;
  }

  if (m.type) {
    seen.push(m.type);
    if (["text.delta", "thinking.delta"].includes(m.type)) return; // too chatty
    log("event:", m.type, JSON.stringify(m).slice(0, 220));

    if (m.type === "run.finished") {
      check("run.finished", true, "ok=" + m.ok + " stopped=" + m.stopped);
      const text = m.text || "";
      check("reply contains PWA-PROTOCOL-OK", text.includes("PWA-PROTOCOL-OK"), JSON.stringify(text.slice(0, 120)));
      check("usage/ctx present", m.usage !== undefined || m.ctx_pct !== undefined,
        "usage=" + JSON.stringify(m.usage) + " ctx_pct=" + m.ctx_pct);
      log("distinct event types:", [...new Set(seen)].join(", "));
      clearTimeout(deadline);
      ws.close();
      process.exit(failures ? 1 : 0);
    }
    if (m.type === "server.shutting_down") log("shutting down:", m.reason);
  }
};

ws.onerror = (e) => log("ws error", e.message || e);
ws.onclose = (e) => { if (!seen.includes("run.finished")) log("closed before finish", e.code, e.reason); };