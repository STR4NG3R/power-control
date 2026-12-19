"use strict";
// Pagina de inicio de sesion del dashboard (sin innerHTML).

const $ = (id) => document.getElementById(id);

function show(msg, ok) {
  $("msg").textContent = msg;
  $("msg").className = "small " + (ok ? "ok-text" : "crit-text");
}

async function status() {
  try {
    const r = await fetch("/api/auth", { cache: "no-store", credentials: "same-origin" });
    const s = await r.json();
    if (s.logged_in) { location.replace("/"); return; }
    if (s.error) show(s.error, false);
    if (!s.configured) {
      $("login").hidden = true;
      $("setup").hidden = false;
      return;
    }
    $("user").focus();
  } catch (e) {
    show("sin conexión con el agente (" + e.message + ")", false);
  }
}

document.addEventListener("DOMContentLoaded", () => {
  $("login").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const btn = $("submit");
    btn.disabled = true;
    show("comprobando…", true);
    try {
      const r = await fetch("/api/login", {
        method: "POST", credentials: "same-origin", cache: "no-store",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ user: $("user").value, password: $("password").value }),
      });
      const d = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(d.error || "HTTP " + r.status);
      location.replace("/");
    } catch (e) {
      show(e.message, false);
      $("password").select();
    } finally {
      btn.disabled = false;
    }
  });
  status();
});
