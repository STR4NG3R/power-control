"use strict";
// Dashboard de power-agent (solo en http://127.0.0.1:8770/).
// Solo usa textContent / createElement (nunca innerHTML) para que nombres de
// procesos, interfaces o nodos no puedan inyectar HTML.

const REFRESH_MS = 2000;
const NODES_MS = 5000;
const NODES_BUSY_MS = 2000; // mientras un nodo enciende/apaga/suspende
const PENDING_LABEL = { waking: "encendiendo…", shutting_down: "apagando…", suspending: "suspendiendo…" };
const HIST_MAX = 90;
let cpuHist = [];
let selected = "";       // "" = este equipo
let selfId = "";

const $ = (id) => document.getElementById(id);

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined && text !== null) e.textContent = String(text);
  return e;
}

function fmtBytes(n) {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0;
  n = Number(n) || 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return (i ? n.toFixed(1) : Math.round(n)) + " " + units[i];
}
const fmtRate = (n) => fmtBytes(n) + "/s";

// "usado / total" compartiendo la unidad del total: "167.0 / 363.1 GiB"
function fmtPair(used, total) {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0, t = Number(total) || 0;
  while (t >= 1024 && i < units.length - 1) { t /= 1024; i++; }
  const u = (Number(used) || 0) / Math.pow(1024, i);
  return u.toFixed(1) + " / " + t.toFixed(1) + " " + units[i];
}

function fmtUptime(s) {
  s = Math.floor(s || 0);
  const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60);
  return (d ? d + "d " : "") + h + "h " + m + "m";
}

function fmtAge(s) {
  s = Math.round(s || 0);
  if (s < 120) return s + " s";
  if (s < 7200) return Math.round(s / 60) + " min";
  if (s < 172800) return Math.round(s / 3600) + " h";
  return Math.round(s / 86400) + " d";
}

const level = (pct, warn = 60, crit = 85) => (pct >= crit ? "crit" : pct >= warn ? "warn" : "ok");

function bar(label, pct, text, warn, crit) {
  const p = Math.max(0, Math.min(100, Number(pct) || 0));
  const row = el("div", "row");
  const b = el("div", "bar");
  b.setAttribute("role", "progressbar");
  b.setAttribute("aria-label", label);
  b.setAttribute("aria-valuemin", "0");
  b.setAttribute("aria-valuemax", "100");
  b.setAttribute("aria-valuenow", String(Math.round(p)));
  const fill = el("span", "fill " + level(p, warn, crit));
  fill.style.width = p + "%";
  b.append(fill);
  row.append(el("span", "lbl", label), b, el("span", "val", text ?? p.toFixed(0) + "%"));
  return row;
}

// cols: [{h: "titulo", num: bool}], rows: array de arrays (texto o {text, cls, node})
function fillTable(table, cols, rows, rowCls) {
  const thead = el("thead");
  const hr = el("tr");
  for (const c of cols) {
    const th = el("th", c.num ? "num" : "", c.h);
    th.scope = "col";
    hr.append(th);
  }
  thead.append(hr);
  const tbody = el("tbody");
  rows.forEach((r, ri) => {
    const tr = el("tr", rowCls ? rowCls(ri) : "");
    r.forEach((cell, i) => {
      const isObj = cell !== null && typeof cell === "object" && !(cell instanceof Node);
      const td = el("td", [cols[i].num ? "num" : "", cols[i].cls || "", isObj ? cell.cls || "" : ""].join(" ").trim(),
        isObj ? cell.text : cell instanceof Node ? null : cell);
      if (cell instanceof Node) td.append(cell);
      else if (isObj && cell.node) td.append(cell.node);
      tr.append(td);
    });
    tbody.append(tr);
  });
  table.replaceChildren(thead, tbody);
}

function drawGraph() {
  const c = $("cpu-graph");
  const dpr = window.devicePixelRatio || 1;
  const w = c.clientWidth, h = c.clientHeight;
  if (c.width !== w * dpr) { c.width = w * dpr; c.height = h * dpr; }
  const ctx = c.getContext("2d");
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, w, h);
  if (cpuHist.length < 2) return;
  const step = w / (HIST_MAX - 1);
  const x0 = w - (cpuHist.length - 1) * step;
  ctx.beginPath();
  ctx.moveTo(x0, h);
  cpuHist.forEach((v, i) => ctx.lineTo(x0 + i * step, h - (v / 100) * (h - 2)));
  ctx.lineTo(w, h);
  ctx.closePath();
  ctx.fillStyle = "rgba(63,185,80,0.25)";
  ctx.fill();
  ctx.beginPath();
  cpuHist.forEach((v, i) => {
    const x = x0 + i * step, y = h - (v / 100) * (h - 2);
    i ? ctx.lineTo(x, y) : ctx.moveTo(x, y);
  });
  ctx.strokeStyle = "#3fb950";
  ctx.lineWidth = 1.5;
  ctx.stroke();
}

function render(s) {
  const st = s.static || {};
  $("host").textContent = st.hostname || "?";
  document.title = (st.hostname || "power-agent") + " · power-agent";
  const meta = [st.model, st.os, st.kernel, st.cpus + " cpus", "up " + fmtUptime(s.uptime_s)];
  if ((s.load || []).length) meta.push("load " + s.load.map((l) => l.toFixed(2)).join(" "));
  $("meta").textContent = meta.filter(Boolean).join("  ·  ");

  const total = s.cpu.total;
  cpuHist.push(total);
  if (cpuHist.length > HIST_MAX) cpuHist.shift();
  drawGraph();
  $("cpu-graph").setAttribute("aria-label", "Uso total de CPU: " + total.toFixed(0) + "%");
  $("cpu-total").replaceChildren(bar("total", total));
  $("cpu-cores").replaceChildren(...(s.cpu.cores || []).map((v, i) => bar("c" + i, v)));
  $("cpu-freq").replaceChildren(...(s.cpufreq || []).map((p) =>
    el("div", "", `cpus ${p.cpus}: ${p.cur_mhz ?? "?"}/${p.max_mhz ?? "?"} MHz · ${p.governor || "?"}`)));

  const m = s.memory;
  const memRows = [bar("ram", m.total ? (100 * m.used) / m.total : 0, fmtPair(m.used, m.total))];
  if (m.swap_total > 0) {
    memRows.push(bar("swap", (100 * m.swap_used) / m.swap_total, fmtPair(m.swap_used, m.swap_total)));
  }
  memRows.push(el("p", "dim small", "disponible " + fmtBytes(m.available) + " · cache " + fmtBytes(m.cached)));
  $("mem").replaceChildren(...memRows);

  renderTemps(s.temps || []);

  $("disks").replaceChildren(...(s.disks || []).map((d) =>
    bar(d.mount, (100 * d.used) / d.total, fmtPair(d.used, d.total), 75, 90)));
  fillTable($("diskio"), [{ h: "disco" }, { h: "lectura", num: true }, { h: "escritura", num: true }],
    (s.diskio || []).map((d) => [d.name, fmtRate(d.read_bps), fmtRate(d.write_bps)]));

  fillTable($("net"), [{ h: "interfaz" }, { h: "estado" }, { h: "↓ rx", num: true }, { h: "↑ tx", num: true },
    { h: "total rx", num: true }, { h: "total tx", num: true }],
  (s.net || []).map((n) => [n.name,
    { text: n.state || "?", cls: n.state === "up" ? "ok-text" : n.state === "down" ? "crit-text" : "" },
    fmtRate(n.rx_bps), fmtRate(n.tx_bps), fmtBytes(n.rx_total), fmtBytes(n.tx_total)]));

  $("h-proc").textContent = "procesos (" + s.procs.count + ")";
  fillTable($("procs"), [{ h: "pid", num: true }, { h: "usuario" }, { h: "nombre", cls: "name" }, { h: "est" },
    { h: "cpu%", num: true }, { h: "mem%", num: true }, { h: "rss", num: true }],
  s.procs.top.map((p) => [p.pid, p.user, p.name, p.state,
    { text: p.cpu.toFixed(1), cls: p.cpu >= 50 ? "warn-text" : "" }, p.mem.toFixed(1), fmtBytes(p.rss)]));
}

// Temperaturas por grupo. Umbrales (aviso, critico) por tipo; si el sensor
// informa su maximo/critico, se usan esos.
const TEMP_GROUPS = [
  ["cpu", "cpu", 75, 90], ["gpu", "gpu", 80, 90], ["disk", "discos", 50, 60], ["board", "placa", 70, 85],
  ["net", "red", 70, 85], ["battery", "batería", 45, 55], ["other", "otros", 70, 85],
];

function renderTemps(temps) {
  const out = [];
  for (const [g, label, warn, crit] of TEMP_GROUPS) {
    const list = temps.filter((t) => (t.group || "other") === g);
    if (!list.length) continue;
    out.push(el("div", "tgroup", label));
    for (const t of list) {
      const name = t.name.replace(/-thermal$/, "");
      if (t.state === "standby") {
        const row = el("div", "row");
        row.append(el("span", "lbl", name), el("span", "dim small", "en reposo (no se despierta para leerlo)"), el("span"));
        out.push(row);
        continue;
      }
      const c = t.crit || crit;
      const w = t.high && t.high < c ? t.high : Math.min(warn, c - 5);
      const b = bar(name, t.c, t.c.toFixed(1) + " °C", w, c);
      b.title = name + (t.crit ? ` · crítico ${t.crit} °C` : "");
      out.push(b);
    }
  }
  $("temps").replaceChildren(...(out.length ? out : [el("p", "dim small", "sin sensores de temperatura disponibles")]));
}

async function tick() {
  const status = $("status");
  try {
    const q = selected ? "?node=" + encodeURIComponent(selected) : "";
    const r = checkAuth(await fetch("/api/stats" + q, { cache: "no-store", credentials: "same-origin" }));
    const s = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(s.error || "HTTP " + r.status);
    if (s && s.cpu) {
      render(s);
      status.textContent = (selected || "este equipo") + " · " + new Date().toLocaleTimeString();
      status.className = "ok";
    }
  } catch (e) {
    status.textContent = (selected || "este equipo") + ": sin datos (" + e.message + ")";
    status.className = "crit";
  } finally {
    setTimeout(tick, REFRESH_MS);
  }
}

// ------------------------------------------------------------------ nodos

function toast(msg, ok) {
  const t = $("toast");
  t.textContent = msg;
  t.className = "small " + (ok ? "ok-text" : "crit-text");
}

// Sesion caducada o contrasena cambiada: volver al login.
function checkAuth(r) {
  if (r.status === 401) {
    location.replace("/login");
    throw new Error("sesión cerrada");
  }
  return r;
}

async function post(url, body, method = "POST") {
  const r = checkAuth(await fetch(url, {
    method, credentials: "same-origin", cache: "no-store",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body || {}),
  }));
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || "HTTP " + r.status);
  return data;
}

const ACTION_LABEL = { shutdown: "apagar", suspend: "suspender" };
const WOL_LABEL = {
  on: { text: "WoL activado", cls: "ok-text" },
  off: { text: "WoL desactivado", cls: "warn-text" },
  unsupported: { text: "sin soporte de WoL", cls: "crit-text" },
  unknown: { text: "WoL: ?", cls: "dim" },
};

function button(text, onClick, opts = {}) {
  const b = el("button", opts.danger ? "danger" : "", text);
  b.type = "button";
  b.disabled = !!opts.disabled;
  if (opts.title) b.title = opts.title;
  b.addEventListener("click", async (ev) => {
    ev.stopPropagation();
    if (opts.confirm && !window.confirm(opts.confirm)) return;
    b.disabled = true;
    try {
      toast(await onClick() || "listo", true);
    } catch (e) {
      toast(e.message, false);
    } finally {
      b.disabled = !!opts.disabled;
      tickNodes(true);
    }
  });
  return b;
}

function selectNode(id) {
  if (selected === id) return;
  selected = id;
  cpuHist = [];
  lastNodes && renderNodes(lastNodes);
}

function actionsCell(n, isSelf) {
  const box = el("span");
  const enc = encodeURIComponent(n.id);
  // Accion en curso: no ofrecer otra hasta que termine.
  if (n.pending) {
    if (!isSelf) box.append(el("span", "dim small", "esperando respuesta…"));
    return box;
  }
  // Solo las acciones posibles ahora: offline -> encender; online -> apagar/suspender.
  if (!isSelf && n.role === "agent" && !n.online) {
    // Sin soporte de WoL no se ofrece "encender" (la columna estado ya lo explica).
    if (n.wol !== "unsupported") {
      box.append(button("encender", async () => {
        const r = await post(`/api/nodes/${enc}/wake`);
        return `paquete mágico enviado a ${n.id} (${r.mac})`;
      }, {
        disabled: !n.can_wake,
        title: !n.mac ? "MAC desconocida" : n.wol === "off" ? "WoL está desactivado en ese equipo; puede no despertar" : "Wake-on-LAN",
      }));
    }
  }
  if (isSelf && n.wol === "off") {
    box.append(button("activar WoL", async () => {
      const r = await post("/api/wol/enable");
      return (r.done || []).join(" · ") || "Wake-on-LAN activado";
    }, { title: "activa el paquete mágico en la tarjeta de red de este equipo" }));
  }
  if (n.role === "agent" && (n.online || isSelf)) {
    for (const a of n.actions || []) {
      box.append(button(ACTION_LABEL[a] || a, async () => {
        await post(`/api/nodes/${enc}/power`, { action: a });
        return `${ACTION_LABEL[a] || a}: orden enviada a ${n.id}`;
      }, { danger: true, confirm: confirmText(n, a, isSelf) }));
    }
  }
  if (!isSelf) {
    box.append(button("olvidar", async () => {
      await post(`/api/nodes/${enc}`, null, "DELETE");
      if (selected === n.id) selectNode("");
      return `${n.id} eliminado de la lista`;
    }, { confirm: `¿Quitar ${n.id} de los nodos conocidos? Volverá a aparecer si responde.` }));
  }
  return box;
}

// Aviso al apagar algo que despues no se podra encender por red.
function confirmText(n, action, isSelf) {
  let q = `¿${ACTION_LABEL[action] || action} ${n.id}${isSelf ? " (este equipo)" : ""}?`;
  if (action === "shutdown") {
    if (n.os === "darwin") q += "\n\nUn Mac apagado NO se puede encender por red: solo con su botón. Para despertarlo después, usa «suspender».";
    else if (n.wol === "unsupported") q += "\n\nEste equipo no soporta Wake-on-LAN: después no se podrá encender por red.";
    else if (n.wol === "off") q += "\n\nWake-on-LAN está desactivado en este equipo: puede que no se pueda encender por red.";
  }
  return q;
}

let lastNodes = null;

function renderNodes(d) {
  lastNodes = d;
  const me = d.self || {};
  selfId = me.id;
  const list = [{ ...me, ip: (me.ips || []).join(", "), mac: (me.macs || []).join(", "), can_stats: true }]
    .concat(d.nodes || []);
  const anyRelays = list.some((n) => (n.relays || []).length);
  const rows = list.map((n) => {
    const isSelf = !!n.self;
    let idCell = el("span", isSelf ? "ok-text" : "", n.id + (isSelf ? " (este)" : ""));
    if (n.can_stats || isSelf) {
      const b = el("button", "", n.id + (isSelf ? " (este)" : ""));
      b.type = "button";
      b.title = "ver métricas";
      b.setAttribute("aria-pressed", String((selected || selfId) === n.id));
      b.addEventListener("click", () => selectNode(isSelf ? "" : n.id));
      idCell = b;
    }
    // Equipo: modelo y sistema en una celda que puede partirse en dos lineas.
    const equipo = el("span", "", n.model || "");
    if (n.os) equipo.append(el("span", "dim", " · " + n.os));
    const row = [
      { node: idCell },
      n.role === "controller" ? "esp32" : "agente",
      isSelf ? n.ip : `${n.ip}:${n.port}`,
      n.mac || "",
      { node: equipo, cls: "wrap" },
    ];
    if (anyRelays) {
      const rel = el("span");
      (n.relays || []).forEach((r) => rel.append(el("div", r.on ? "ok-text" : "dim", `${r.name} → ${r.agent}: ${r.on ? "on" : "off"}`)));
      row.push({ node: rel });
    }
    const estado = n.pending
      ? el("span", "warn-text", `${PENDING_LABEL[n.pending] || n.pending} ${Math.round(n.pending_s || 0)} s`)
      : el("span", n.online ? "ok-text" : "warn-text", n.online ? "online" : `offline · ${fmtAge(n.age_s)}`);
    if (n.result && !n.pending) estado.append(el("div", "small " + (n.result_ok ? "ok-text" : "crit-text"), n.result));
    const wl = n.role === "agent" ? WOL_LABEL[n.wol || "unknown"] : null;
    if (wl) estado.append(el("div", "small " + wl.cls, wl.text));
    row.push({ node: estado }, { node: actionsCell(n, isSelf) });
    return row;
  });
  const cols = [{ h: "id" }, { h: "tipo" }, { h: "dirección" }, { h: "mac" }, { h: "equipo", cls: "wrap" }];
  if (anyRelays) cols.push({ h: "relés" });
  cols.push({ h: "estado" }, { h: "acciones" });
  fillTable($("nodes"), cols, rows, (i) => ((selected || selfId) === list[i].id ? "selected" : ""));
  $("nodes-empty").textContent = (d.nodes || []).length ? "" : "buscando otros nodos en la LAN (UDP 8766)…";
}

let nodesTimer = null;
async function tickNodes(once) {
  clearTimeout(nodesTimer);
  try {
    const r = checkAuth(await fetch("/api/nodes", { cache: "no-store", credentials: "same-origin" }));
    if (r.ok) renderNodes(await r.json());
  } catch (e) {
    $("nodes-empty").textContent = "no se pudo leer la lista de nodos (" + e.message + ")";
  } finally {
    const busy = lastNodes && (lastNodes.nodes || []).some((n) => n.pending);
    nodesTimer = setTimeout(tickNodes, busy ? NODES_BUSY_MS : NODES_MS);
  }
}

async function session() {
  try {
    const s = await (await fetch("/api/auth", { cache: "no-store", credentials: "same-origin" })).json();
    if (s.auth && s.user) {
      $("who").textContent = s.user;
      $("logout").hidden = false;
    }
  } catch (e) { /* el resto de la pagina ya muestra el error de conexion */ }
}

document.addEventListener("DOMContentLoaded", () => {
  $("logout").addEventListener("click", async () => {
    await fetch("/api/logout", { method: "POST", credentials: "same-origin",
      headers: { "Content-Type": "application/json" }, body: "{}" }).catch(() => {});
    location.replace("/login");
  });
  session();
  $("discover").addEventListener("click", async () => {
    try { await post("/api/discover"); toast("consulta enviada", true); } catch (e) { toast(e.message, false); }
    setTimeout(() => tickNodes(true), 1500);
  });
  $("wake-mac-btn").addEventListener("click", async () => {
    try {
      const r = await post("/api/wake", { mac: $("wake-mac").value });
      toast("paquete mágico enviado a " + r.mac, true);
    } catch (e) { toast(e.message, false); }
  });
  window.addEventListener("resize", drawGraph);
  tick();
  tickNodes();
});
