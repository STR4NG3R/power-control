"use strict";
// Dashboard de power-agent. Solo usa textContent / createElement (nunca innerHTML)
// para que nombres de procesos o interfaces no puedan inyectar HTML.

const REFRESH_MS = 2000;
const HIST_MAX = 90;
const cpuHist = [];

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

// cols: [{h: "titulo", num: bool}], rows: array de arrays (texto o {text, cls})
function fillTable(table, cols, rows) {
  const thead = el("thead");
  const hr = el("tr");
  for (const c of cols) {
    const th = el("th", c.num ? "num" : "", c.h);
    th.scope = "col";
    hr.append(th);
  }
  thead.append(hr);
  const tbody = el("tbody");
  for (const r of rows) {
    const tr = el("tr");
    r.forEach((cell, i) => {
      const isObj = cell !== null && typeof cell === "object";
      const td = el("td", [cols[i].num ? "num" : "", cols[i].cls || "", isObj ? cell.cls : ""].join(" ").trim(),
        isObj ? cell.text : cell);
      if (isObj && cell.node) td.append(cell.node);
      tr.append(td);
    });
    tbody.append(tr);
  }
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
  $("meta").textContent = [st.model, st.os, st.kernel, st.cpus + " cpus",
    "up " + fmtUptime(s.uptime_s), "load " + (s.load || []).map((l) => l.toFixed(2)).join(" ")]
    .filter(Boolean).join("  ·  ");

  // CPU
  const total = s.cpu.total;
  cpuHist.push(total);
  if (cpuHist.length > HIST_MAX) cpuHist.shift();
  drawGraph();
  $("cpu-graph").setAttribute("aria-label", "Uso total de CPU: " + total.toFixed(0) + "%");
  $("cpu-total").replaceChildren(bar("total", total));
  $("cpu-cores").replaceChildren(...s.cpu.cores.map((v, i) => bar("c" + i, v)));
  // Una linea por politica de frecuencia (en RK3588: A55, A76, A76)
  $("cpu-freq").replaceChildren(...(s.cpufreq || []).map((p) =>
    el("div", "", `cpus ${p.cpus}: ${p.cur_mhz ?? "?"}/${p.max_mhz ?? "?"} MHz · ${p.governor ?? "?"}`)));

  // Memoria
  const m = s.memory;
  const memRows = [bar("ram", (100 * m.used) / m.total, fmtPair(m.used, m.total))];
  if (m.swap_total > 0) {
    memRows.push(bar("swap", (100 * m.swap_used) / m.swap_total, fmtPair(m.swap_used, m.swap_total)));
  }
  memRows.push(el("p", "dim small", "disponible " + fmtBytes(m.available) + " · cache " + fmtBytes(m.cached)));
  $("mem").replaceChildren(...memRows);

  // Temperaturas (barra 0–100 °C; aviso 70, critico 85)
  $("temps").replaceChildren(...(s.temps || []).map((t) =>
    bar(t.name.replace(/-thermal$/, ""), t.c, t.c.toFixed(1) + " °C", 70, 85)));
  $("power").textContent = (s.power || []).map((p) => `${p.name}: ${p.volts} V`).join("  ·  ");

  // Discos
  $("disks").replaceChildren(...(s.disks || []).map((d) =>
    bar(d.mount, (100 * d.used) / d.total, fmtPair(d.used, d.total), 75, 90)));
  fillTable($("diskio"), [{ h: "disco" }, { h: "lectura", num: true }, { h: "escritura", num: true }],
    (s.diskio || []).map((d) => [d.name, fmtRate(d.read_bps), fmtRate(d.write_bps)]));

  // Red
  fillTable($("net"), [{ h: "interfaz" }, { h: "estado" }, { h: "↓ rx", num: true }, { h: "↑ tx", num: true },
    { h: "total rx", num: true }, { h: "total tx", num: true }],
  (s.net || []).map((n) => [n.name,
    { text: n.state || "?", cls: n.state === "up" ? "ok-text" : n.state === "down" ? "crit-text" : "" },
    fmtRate(n.rx_bps), fmtRate(n.tx_bps), fmtBytes(n.rx_total), fmtBytes(n.tx_total)]));

  // Procesos
  $("h-proc").textContent = "procesos (" + s.procs.count + ")";
  fillTable($("procs"), [{ h: "pid", num: true }, { h: "usuario" }, { h: "nombre", cls: "name" }, { h: "est" },
    { h: "cpu%", num: true }, { h: "mem%", num: true }, { h: "rss", num: true }],
  s.procs.top.map((p) => [p.pid, p.user, p.name, p.state,
    { text: p.cpu.toFixed(1), cls: p.cpu >= 50 ? "warn-text" : "" }, p.mem.toFixed(1), fmtBytes(p.rss)]));
}

async function tick() {
  const status = $("status");
  try {
    const r = await fetch("/api/stats", { cache: "no-store", credentials: "same-origin" });
    if (!r.ok) throw new Error("HTTP " + r.status);
    const s = await r.json();
    if (s && s.cpu) {
      render(s);
      status.textContent = "actualizado " + new Date().toLocaleTimeString();
      status.className = "ok";
    }
  } catch (e) {
    status.textContent = "sin conexión (" + e.message + ")";
    status.className = "crit";
  } finally {
    setTimeout(tick, REFRESH_MS);
  }
}

window.addEventListener("resize", drawGraph);
document.addEventListener("DOMContentLoaded", tick);

// ------------------------------------------------------------------ nodos descubiertos
const NODES_MS = 10000;

function link(href, text) {
  const a = el("a", "", text);
  a.href = href;           // el agente ya valido ip (IPv4) y puerto
  a.rel = "noopener noreferrer";
  return a;
}

function renderNodes(d) {
  const me = d.self || {};
  const rows = [[{ text: me.id + " (este)", cls: "ok-text" }, "agente", location.host, me.model || "", "",
    { text: "online", cls: "ok-text" }]];
  for (const n of d.nodes || []) {
    const url = `http://${n.ip}:${n.port}/`;
    const relays = (n.relays || []).map((r) => `${r.name}→${r.agent}: ${r.on ? "on" : "off"}`).join(", ");
    rows.push([n.id, n.role === "controller" ? "esp32" : "agente", { node: link(url, `${n.ip}:${n.port}`) },
      n.model || "", relays,
      { text: n.online ? "online" : `visto hace ${Math.round(n.age_s)} s`, cls: n.online ? "ok-text" : "warn-text" }]);
  }
  fillTable($("nodes"), [{ h: "id" }, { h: "tipo" }, { h: "dirección" }, { h: "modelo" }, { h: "relés" },
    { h: "estado" }], rows);
  $("nodes-empty").textContent = !d.discovery ? "descubrimiento desactivado en este agente"
    : (d.nodes || []).length ? "" : "buscando otros nodos (UDP 8766)…";
}

async function tickNodes() {
  try {
    const r = await fetch("/api/nodes", { cache: "no-store", credentials: "same-origin" });
    if (r.ok) renderNodes(await r.json());
  } catch (e) {
    $("nodes-empty").textContent = "no se pudo leer la lista de nodos (" + e.message + ")";
  } finally {
    setTimeout(tickNodes, NODES_MS);
  }
}
document.addEventListener("DOMContentLoaded", tickNodes);
