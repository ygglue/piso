(function () {
  let state = { user: null, rates: [], subvendos: [], settings: {}, dev_mode: false };
  let ws = null;
  let activeVendo = "vendo-1";
  let coinCountdownTimer = null;
  let localTickTimer = null;

  const $ = (id) => document.getElementById(id);

  // Deterministic 64-bit FNV-1a hex hash (works over plain HTTP://10.0.0.1 where crypto.subtle is disabled)
  function hashString(str) {
    let h1 = 0xdeadbeef, h2 = 0x41c6ce57;
    for (let i = 0; i < str.length; i++) {
      const ch = str.charCodeAt(i);
      h1 = Math.imul(h1 ^ ch, 2654435761);
      h2 = Math.imul(h2 ^ ch, 1597334677);
    }
    h1 = Math.imul(h1 ^ (h1 >>> 16), 2246822507) ^ Math.imul(h2 ^ (h2 >>> 13), 3266489909);
    h2 = Math.imul(h2 ^ (h2 >>> 16), 2246822507) ^ Math.imul(h1 ^ (h1 >>> 13), 3266489909);
    return (h2 >>> 0).toString(16).padStart(8, "0") + (h1 >>> 0).toString(16).padStart(8, "0");
  }

  function getCanvasFP() {
    try {
      const c = document.createElement("canvas");
      c.width = 220;
      c.height = 40;
      const ctx = c.getContext("2d");
      ctx.textBaseline = "top";
      ctx.font = "14px Arial";
      ctx.fillStyle = "#f60";
      ctx.fillRect(10, 5, 60, 20);
      ctx.fillStyle = "#069";
      ctx.fillText("PisoWiFi-FP-1", 12, 10);
      return c.toDataURL().slice(-64);
    } catch {
      return "";
    }
  }

  function getWebGLFP() {
    try {
      const c = document.createElement("canvas");
      const gl = c.getContext("webgl") || c.getContext("experimental-webgl");
      if (!gl) return "";
      const dbg = gl.getExtension("WEBGL_debug_renderer_info");
      if (!dbg) return gl.getParameter(gl.RENDERER) || "";
      return (gl.getParameter(dbg.UNMASKED_VENDOR_WEBGL) || "") + "|" + (gl.getParameter(dbg.UNMASKED_RENDERER_WEBGL) || "");
    } catch {
      return "";
    }
  }

  async function getDeviceModel() {
    try {
      if (navigator.userAgentData && navigator.userAgentData.getHighEntropyValues) {
        const info = await navigator.userAgentData.getHighEntropyValues(["model", "platform"]);
        if (info.model) return info.model;
      }
    } catch {}
    const m = navigator.userAgent.match(/\(([^)]+)\)/);
    return m ? m[1].split(";").slice(0, 2).join(" ").trim() : "";
  }

  async function computeFingerprint() {
    const model = await getDeviceModel();
    const raw = [
      screen.width + "x" + screen.height + "x" + (window.devicePixelRatio || 1),
      navigator.hardwareConcurrency || 0,
      navigator.deviceMemory || 0,
      Intl.DateTimeFormat().resolvedOptions().timeZone || "",
      navigator.language || "",
      navigator.platform || "",
      model,
      getWebGLFP(),
      getCanvasFP()
    ].join("||");
    return { fp_hash: hashString(raw), device_model: model };
  }

  function idbGet(key) {
    return new Promise((resolve) => {
      try {
        const req = indexedDB.open("piso_store", 1);
        req.onupgradeneeded = () => req.result.createObjectStore("kv");
        req.onsuccess = () => {
          const tx = req.result.transaction("kv", "readonly");
          const get = tx.objectStore("kv").get(key);
          get.onsuccess = () => resolve(get.result || "");
          get.onerror = () => resolve("");
        };
        req.onerror = () => resolve("");
      } catch {
        resolve("");
      }
    });
  }

  function idbSet(key, val) {
    try {
      const req = indexedDB.open("piso_store", 1);
      req.onupgradeneeded = () => req.result.createObjectStore("kv");
      req.onsuccess = () => {
        const tx = req.result.transaction("kv", "readwrite");
        tx.objectStore("kv").put(val, key);
      };
    } catch {}
  }

  function fmtTime(sec) {
    sec = Math.max(0, Math.floor(sec || 0));
    const h = String(Math.floor(sec / 3600)).padStart(2, "0");
    const m = String(Math.floor((sec % 3600) / 60)).padStart(2, "0");
    const s = String(sec % 60).padStart(2, "0");
    return `${h}:${m}:${s}`;
  }

  function showToast(msg) {
    const el = $("toast");
    el.textContent = msg;
    el.classList.remove("hidden");
    setTimeout(() => el.classList.add("hidden"), 4000);
  }

  function renderUser() {
    const u = state.user;
    if (!u) return;

    $("timer-display").textContent = u.is_vip ? "VIP UNLIMITED" : fmtTime(u.remaining_seconds);
    const badge = $("status-badge");
    badge.className = "badge badge-" + (u.status || "idle");
    badge.textContent = u.is_vip ? "VIP" : (u.status || "idle");

    $("device-meta").textContent = `${u.display_name || "Device"} • ${u.current_mac || ""}`;

    const allowPause = state.settings.allow_pause !== false;
    $("btn-pause").classList.toggle("hidden", !(allowPause && u.status === "active" && u.remaining_seconds > 0 && !u.is_vip));
    $("btn-resume").classList.toggle("hidden", !(u.status === "paused" && u.remaining_seconds > 0));
    $("btn-insert-coin").disabled = u.status === "banned";
  }

  function renderRates() {
    const wrap = $("rates-list");
    wrap.innerHTML = "";
    (state.rates || []).forEach((r) => {
      const div = document.createElement("div");
      div.className = "rate-item";
      div.innerHTML = `<span class="rate-price">₱${r.amount_php}</span><span class="rate-time">${r.label || fmtTime(r.duration_seconds)}</span>`;
      wrap.appendChild(div);
    });
  }

  function renderVendos() {
    const sel = $("vendo-select");
    sel.innerHTML = "";
    const list = state.subvendos || [];
    const online = list.filter((v) => v.online);
    const choices = online.length > 0 ? online : list;
    choices.forEach((v) => {
      const opt = document.createElement("option");
      opt.value = v.code;
      opt.textContent = `${v.name}${v.location ? " (" + v.location + ")" : ""}${v.online ? "" : " [Offline]"}`;
      sel.appendChild(opt);
    });
    if (choices.length > 0) activeVendo = choices[0].code;
    $("vendo-select-wrap").classList.toggle("hidden", choices.length <= 1);
  }

  function connectWS(token) {
    if (ws) { try { ws.close(); } catch {} }
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    ws = new WebSocket(`${proto}//${location.host}/api/portal/ws?token=${encodeURIComponent(token)}`);
    ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data);
        if (msg.type === "state" && msg.user) {
          state.user = msg.user;
          renderUser();
        } else if (msg.type === "coin_received") {
          $("coin-inserted").textContent = "₱" + msg.total_pesos;
          if (state.user) {
            state.user.remaining_seconds = msg.remaining_seconds;
            state.user.status = msg.status;
            renderUser();
          }
          showToast(`+₱${msg.pesos} added!`);
        }
      } catch {}
    };
  }

  async function identify() {
    let tokLocal = localStorage.getItem("piso_uid") || "";
    if (!tokLocal) tokLocal = await idbGet("piso_uid");
    const fp = await computeFingerprint();
    const res = await fetch("/api/portal/identify", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        token_local: tokLocal,
        token_etag: window.__PISO_ETAG_TOKEN || "",
        fp_hash: fp.fp_hash,
        device_model: fp.device_model
      })
    });
    const data = await res.json();
    if (!res.ok) {
      showToast(data.error || "Identify failed");
      return;
    }
    state = data;
    if (state.user && state.user.device_token) {
      localStorage.setItem("piso_uid", state.user.device_token);
      idbSet("piso_uid", state.user.device_token);
    }
    if (state.settings.portal_title) {
      $("portal-title").textContent = state.settings.portal_title;
      document.title = state.settings.portal_title;
    }
    if (state.settings.portal_announcement) {
      $("announcement").textContent = state.settings.portal_announcement;
      $("announcement").classList.remove("hidden");
    }
    $("dev-panel").classList.toggle("hidden", !state.dev_mode);
    renderUser();
    renderRates();
    renderVendos();
    connectWS(state.user.device_token);
    if (state.match_tier === "token" || state.match_tier === "fingerprint") {
      showToast(`Session synced (${state.match_tier})`);
    }
  }

  $("vendo-select").addEventListener("change", (e) => { activeVendo = e.target.value; });

  $("btn-insert-coin").addEventListener("click", async () => {
    const res = await fetch("/api/portal/coin/start", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ subvendo_code: activeVendo })
    });
    const data = await res.json();
    if (!res.ok) {
      showToast(data.error || "Vendo busy or offline");
      return;
    }
    $("coin-inserted").textContent = "₱0";
    $("coin-modal").classList.remove("hidden");
    $("btn-insert-coin").classList.add("hidden");
    let left = data.timeout_sec || 60;
    $("coin-countdown").textContent = left + "s";
    clearInterval(coinCountdownTimer);
    coinCountdownTimer = setInterval(() => {
      left--;
      $("coin-countdown").textContent = Math.max(0, left) + "s";
      if (left <= 0) closeCoinPanel();
    }, 1000);
  });

  async function closeCoinPanel() {
    clearInterval(coinCountdownTimer);
    $("coin-modal").classList.add("hidden");
    $("btn-insert-coin").classList.remove("hidden");
    await fetch("/api/portal/coin/stop", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ subvendo_code: activeVendo })
    });
  }

  $("btn-coin-done").addEventListener("click", closeCoinPanel);

  $("btn-pause").addEventListener("click", async () => {
    const res = await fetch("/api/portal/pause", { method: "POST" });
    const data = await res.json();
    if (data.user) { state.user = data.user; renderUser(); }
  });

  $("btn-resume").addEventListener("click", async () => {
    const res = await fetch("/api/portal/resume", { method: "POST" });
    const data = await res.json();
    if (data.user) { state.user = data.user; renderUser(); }
  });

  $("voucher-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const code = $("voucher-input").value.trim();
    if (!code) return;
    const res = await fetch("/api/portal/voucher", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code })
    });
    const data = await res.json();
    if (!res.ok) {
      showToast(data.error || "Invalid voucher");
      return;
    }
    $("voucher-input").value = "";
    state.user = data.user;
    renderUser();
    showToast("Voucher redeemed!");
  });

  // Dev simulator helpers
  window.devDropCoin = async (pesos) => {
    const res = await fetch("/api/dev/coin", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ subvendo_code: activeVendo, pesos })
    });
    const data = await res.json();
    if (!res.ok) showToast(data.error || "Click Insert Coin first");
  };

  window.devRoam = async (wipeStorage) => {
    const oldMac = state.user ? state.user.current_mac : "";
    await fetch("/api/dev/roam", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ old_mac: oldMac, old_alive: false })
    });
    if (wipeStorage) {
      localStorage.removeItem("piso_uid");
      document.cookie = "piso_uid=; Max-Age=0; path=/";
      window.__PISO_ETAG_TOKEN = "";
    }
    await identify();
  };

  localTickTimer = setInterval(() => {
    if (state.user && state.user.status === "active" && !state.user.is_vip && state.user.remaining_seconds > 0) {
      state.user.remaining_seconds--;
      $("timer-display").textContent = fmtTime(state.user.remaining_seconds);
    }
  }, 1000);

  identify();
})();
