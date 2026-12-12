(() => {
let HOST = null; // Spacelift UI base URL, from the snapshot
const REFRESH = 60000;
const $ = id => document.getElementById(id);
const el = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text != null) e.textContent = String(text); return e; };
const TIERS = [
  ["running", "Running", "#4fb3e8"],
  ["tracked", "Tracked", "#ff7a1a"],
  ["preview", "PR preview", "#6d83e8"],
  ["other", "Other", "#a777d6"],
  ["drift", "Drift", "#9aa8b8"],
];
const TIER_LABEL = Object.fromEntries(TIERS.map(t => [t[0], t[1]]));
const state = { pools: null, queues: {}, locks: null, lockTotal: 0, storedAt: null, selected: null, error: null };

function tierOf(n) {
  const r = n.run || {};
  if (r.state && r.state !== "READY" && r.state !== "QUEUED") return "running";
  if (r.driftDetection) return "drift";
  if (r.type === "TRACKED") return "tracked";
  if (r.type === "PROPOSED") return "preview";
  return "other";
}
function age(ts) {
  if (!ts) return "";
  let s = Math.max(0, Math.floor(Date.now() / 1000 - ts));
  if (s < 60) return s + "s";
  const m = Math.floor(s / 60); if (m < 60) return m + "m";
  const h = Math.floor(m / 60); if (h < 48) return h + "h " + (m % 60) + "m";
  return Math.floor(h / 24) + "d " + (h % 24) + "h";
}
const safeId = v => /^[A-Za-z0-9_.\-]+$/.test(String(v || "")) ? String(v) : null;
function runLink(stackId, runId, text) {
  const s = safeId(stackId), r = safeId(runId);
  if (!s || !r || !HOST) return el("span", null, text);
  const a = el("a", "run", text); a.href = HOST + "/stack/" + s + "/run/" + r; a.target = "_blank"; a.rel = "noopener"; return a;
}
function stackLink(stackId, text) {
  const s = safeId(stackId); if (!s || !HOST) return el("span", null, text);
  const a = el("a", null, text); a.href = HOST + "/stack/" + s; a.target = "_blank"; a.rel = "noopener"; return a;
}
function tierPill(t) { return el("span", "tier t-" + t, TIER_LABEL[t] || t); }
function td(content, cls) { const c = el("td", cls); if (content instanceof Node) c.appendChild(content); else c.textContent = content == null ? "" : String(content); return c; }

function allQueued() {
  const out = [];
  for (const [poolId, list] of Object.entries(state.queues)) for (const n of list) out.push({ ...n, poolId, tier: tierOf(n) });
  return out.sort((a, b) => a.position - b.position);
}

function render() {
  const q = allQueued();
  const pools = state.pools || [];
  const busy = pools.reduce((s, p) => s + (p.busyWorkers || 0), 0);
  const total = pools.reduce((s, p) => s + (p.workersCount || 0), 0);
  const pending = pools.reduce((s, p) => s + (p.pendingRuns || 0), 0);
  const real = q.filter(n => n.tier !== "drift" && n.tier !== "running");
  // ordering check: any real work with READY drift at a lower position?
  const inverted = real.filter(n => q.some(d => d.tier === "drift" && d.position < n.position));
  const locks = state.locks || [];

  // band
  const figs = $("figs"); figs.replaceChildren();
  const fig = (v, l, alert) => { const f = el("div", "fig" + (alert ? " alert" : "")); f.append(el("b", null, v), el("span", null, l)); figs.appendChild(f); };
  if (state.pools) {
    fig(busy + " / " + total, "workers busy");
    fig(pending, "runs waiting for a worker");
    fig(real.length, "of them real work (not drift)");
  }
  if (state.locks) fig(state.lockTotal, "tracked runs waiting on a stack lock", state.lockTotal > 0);
  let finding = "Loading live data from Spacelift…";
  if (state.pools && Object.keys(state.queues).length) {
    const parts = [];
    if (inverted.length) parts.push(inverted.length + " real run" + (inverted.length > 1 ? "s are" : " is") + " queued behind drift detection.");
    else if (real.length) parts.push("Nothing real is stuck behind drift: all " + real.length + " non-drift run" + (real.length > 1 ? "s are" : " is") + " ahead of every drift run.");
    else parts.push("The worker queue is all drift detection right now; no real work is waiting for a worker.");
    if (state.locks && state.lockTotal) parts.push(state.lockTotal + " tracked runs are held by a stack lock instead.");
    finding = parts.join(" ");
  }
  $("finding").textContent = finding;
  $("meta").textContent = state.storedAt ? "Data from " + new Date(state.storedAt).toLocaleString() + " · refreshes every minute" + (state.error ? " · last refresh failed, showing older data" : "") : "";

  // tiers
  const body = $("tierBody"); body.replaceChildren();
  const bars = $("bars"); bars.replaceChildren();
  const counts = {};
  for (const [t] of TIERS) counts[t] = q.filter(n => n.tier === t);
  const visible = q.length || 1;
  for (const [t, label, color] of TIERS) {
    const list = counts[t];
    let n = list.length;
    if (t === "drift" && pending > q.filter(x => x.tier !== "running").length) n += pending - q.filter(x => x.tier !== "running").length; // past the 500 the API shows
    const bar = el("div"); bar.style.width = (100 * list.length / visible) + "%"; bar.style.background = color; bar.title = label; bars.appendChild(bar);
    const oldest = list.reduce((m, x) => Math.min(m, x.run.createdAt || Infinity), Infinity);
    const front = list[0];
    const tr = el("tr");
    tr.append(td(tierPill(t)), td(n, "num"), td(list.length ? age(oldest) : "", "num"),
      td(front ? (() => { const s = el("span"); s.append("#" + front.position + " · ", runLink(front.stackId, front.run.id, front.stackName || front.stackId)); return s; })() : "", "hide-sm"));
    body.appendChild(tr);
  }
  $("orderNote").replaceChildren();
  if (q.length) {
    const s = el("span", inverted.length ? "warn" : "ok", inverted.length ? "Ordering check: drift is ahead of real work for " + inverted.length + " run(s)." : "Ordering check: no non-drift run has a drift run ahead of it.");
    $("orderNote").append(s, " Drift and other runs all show priority “normal” in Spacelift, so the UI doesn't show this split. The API returns only the first 500 positions; the drift count adds the rest of the pool's waiting runs, assumed to be drift.");
  }

  // real work
  const rb = $("realBody"); rb.replaceChildren();
  const realAll = q.filter(n => n.tier !== "drift");
  if (!realAll.length) { const tr = el("tr"); const c = td("Nothing but drift detection is in the worker queue."); c.colSpan = 6; tr.appendChild(c); rb.appendChild(tr); }
  for (const n of realAll) {
    const driftAhead = q.filter(d => d.tier === "drift" && d.position < n.position).length;
    const tr = el("tr", "pick" + (state.selected === n.run.id ? " sel" : ""));
    tr.append(td(n.position, "num"), td(tierPill(n.tier)), td(runLink(n.stackId, n.run.id, n.stackName || n.stackId)), td(n.run.state, "hide-sm"), td(age(n.run.createdAt), "num"), td(driftAhead, "num" + (driftAhead ? " warn" : "")));
    tr.addEventListener("click", ev => { if (ev.target.tagName === "A") return; select(n.run.id); });
    rb.appendChild(tr);
  }

  // locks
  const lb = $("lockBody"); lb.replaceChildren();
  const groups = new Map();
  for (const x of locks) {
    const b = x.stack && x.stack.blocker; const key = (x.stack && x.stack.id) + "|" + (b ? b.id : "none");
    if (!groups.has(key)) groups.set(key, { stack: x.stack, blocker: b, runs: [] });
    groups.get(key).runs.push(x.run);
  }
  const gl = [...groups.values()].sort((a, b) => ((a.blocker && a.blocker.createdAt) || 0) - ((b.blocker && b.blocker.createdAt) || 0));
  if (state.locks && !gl.length) { const tr = el("tr"); const c = td("No tracked runs are waiting on a stack lock."); c.colSpan = 5; tr.appendChild(c); lb.appendChild(tr); }
  for (const g of gl) {
    const tr = el("tr");
    const held = g.blocker ? (() => { const s = el("span"); s.append(runLink(g.stack.id, g.blocker.id, g.blocker.state + (g.blocker.driftDetection ? " (drift)" : " " + (g.blocker.type || "").toLowerCase()))); return s; })() : "nothing reported";
    const oldest = g.runs.reduce((m, r) => Math.min(m, r.createdAt || Infinity), Infinity);
    tr.append(td(stackLink(g.stack.id, g.stack.name || g.stack.id)), td(held), td(g.blocker ? age(g.blocker.createdAt) : "", "num"), td(g.runs.length, "num"), td(age(oldest), "num hide-sm"));
    lb.appendChild(tr);
  }
  $("lockNote").textContent = state.locks ? (state.lockTotal > locks.length ? "Showing the newest " + locks.length + " of " + state.lockTotal + "." : "") + " An UNCONFIRMED run holds its stack until someone confirms or discards it, and the queued runs behind it wait." : "";

  if (state.selected) showSelected(state.selected, true);
}

function showSelected(runId, quiet) {
  const box = $("lookResult"); box.replaceChildren();
  const q = allQueued();
  const me = q.find(n => n.run.id === runId);
  if (me) {
    const ahead = q.filter(n => n.position < me.position);
    const p = el("p"); p.append("Run ", runLink(me.stackId, me.run.id, me.stackName || me.stackId), " is at position " + me.position + " (" + (TIER_LABEL[me.tier] || me.tier) + ", " + me.run.state + ", " + age(me.run.createdAt) + " old). ");
    if (me.tier === "running") p.append("It already has a worker.");
    else p.append(ahead.length ? ahead.length + " run(s) are ahead of it:" : "Nothing is ahead of it; it gets the next free worker.");
    box.appendChild(p);
    if (ahead.length && me.tier !== "running") {
      const t = el("table"); const tb = el("tbody");
      const h = el("tr"); ["Tier", "Runs ahead", "Examples"].forEach((x, i) => h.appendChild(el("th", i === 1 ? "num" : null, x))); t.appendChild(el("thead")).appendChild(h);
      for (const [tier] of TIERS) {
        const list = ahead.filter(n => n.tier === tier); if (!list.length) continue;
        const ex = el("span"); list.slice(0, 5).forEach((n, i) => { if (i) ex.append(", "); ex.append("#" + n.position + " ", runLink(n.stackId, n.run.id, n.stackName || n.stackId)); }); if (list.length > 5) ex.append(" …");
        const tr = el("tr"); tr.append(td(tierPill(tier)), td(list.length, "num"), td(ex)); tb.appendChild(tr);
      }
      t.appendChild(tb); box.appendChild(t);
    }
    return true;
  }
  const lock = (state.locks || []).find(x => x.run.id === runId);
  if (lock) {
    const p = el("p"); const b = lock.stack.blocker;
    p.append("Run ", runLink(lock.stack.id, runId, lock.stack.name || lock.stack.id), " isn't in the worker queue. It's QUEUED behind the stack lock");
    if (b) p.append(", held by ", runLink(lock.stack.id, b.id, b.id), " (" + b.state + ", " + age(b.createdAt) + " old). That run has to be confirmed or discarded first.");
    else p.append(".");
    box.appendChild(p); return true;
  }
  if (!quiet) box.appendChild(el("p", "note", "Looking it up…"));
  return false;
}

function select(runId) {
  state.selected = runId; $("runInput").value = runId; render();
  document.querySelector("section").scrollIntoView({ behavior: "smooth" });
}

async function lookup() {
  const raw = $("runInput").value.trim();
  const m = raw.match(/run\/([A-Za-z0-9]+)/) || raw.match(/^([A-Za-z0-9]{20,32})$/);
  const box = $("lookResult");
  if (!m) { box.replaceChildren(el("p", "note", "That doesn't look like a run ID or run link.")); return; }
  const id = m[1].toUpperCase();
  state.selected = id; render();
  if (showSelected(id)) return;
  try {
    const res = await fetch("/api/runs/" + encodeURIComponent(id), { headers: { Accept: "application/json" } });
    if (res.status === 404) { box.replaceChildren(el("p", null, "Spacelift didn't find that run.")); return; }
    if (!res.ok) throw new Error(String(res.status));
    const r = (await res.json()).run;
    box.replaceChildren();
    if (!r) { box.appendChild(el("p", null, "Spacelift didn't find that run.")); return; }
    box.appendChild(el("p", null, "That run is " + r.state + " (" + (r.driftDetection ? "drift detection" : (r.type || "").toLowerCase()) + ", " + age(r.createdAt) + " old). It isn't waiting for a worker in a private pool or on a stack lock, so there's nothing queued ahead of it here."));
  } catch (e) { box.replaceChildren(el("p", "note", "Couldn't look it up right now.")); }
}
$("lookBtn").addEventListener("click", lookup);
$("runInput").addEventListener("keydown", e => { if (e.key === "Enter") lookup(); });

function showStatus(text) { const s = $("status"); s.replaceChildren(el("span", null, text)); s.classList.remove("hidden"); }
function clearStatus() { $("status").classList.add("hidden"); }

function apply(snap) {
  if (snap.spaceliftUrl && /^https:\/\/[A-Za-z0-9.\-]+$/.test(snap.spaceliftUrl)) HOST = snap.spaceliftUrl;
  state.error = snap.error || null;
  if (!snap.fetchedAt) { showStatus(snap.error ? "Couldn't read from Spacelift yet. Trying again shortly." : "Waiting for the first data from Spacelift…"); return; }
  if (snap.error) showStatus("The last refresh from Spacelift failed, so this shows the data from " + new Date(snap.fetchedAt).toLocaleTimeString() + ".");
  else clearStatus();
  state.storedAt = new Date(snap.fetchedAt).getTime();
  state.pools = snap.pools || [];
  state.queues = snap.queues || {};
  state.locks = (snap.locks && snap.locks.items) || [];
  state.lockTotal = (snap.locks && snap.locks.total) || 0;
}

async function refresh() {
  try {
    const res = await fetch("/api/snapshot", { headers: { Accept: "application/json" }, cache: "no-store" });
    if (!res.ok) throw new Error(String(res.status));
    apply(await res.json());
  } catch (e) {
    showStatus("Couldn't reach the queue service. Trying again shortly.");
  }
  render();
}
refresh();
setInterval(refresh, REFRESH);
setInterval(render, 30000);
})();
