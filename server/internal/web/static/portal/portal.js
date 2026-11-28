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

    $("device-meta").textContent = (u.display_name || u.device_model || "Connected Device") + (u.current_ip ? ` • ${u.current_ip}` : "");
    const idEl = $("user-info-id");
    if (idEl) idEl.textContent = u.public_id || (u.id ? String(u.id) : "—");
    const macEl = $("user-info-mac");
    if (macEl) macEl.textContent = (u.current_mac || "—").toUpperCase();

    const allowPause = state.settings.allow_pause !== false;
    $("btn-pause").classList.toggle("hidden", !(allowPause && u.status === "active" && u.remaining_seconds > 0 && !u.is_vip));
    $("btn-resume").classList.toggle("hidden", !(u.status === "paused" && u.remaining_seconds > 0));
    syncInternetControls();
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

  const isPreview = new URLSearchParams(location.search).get("preview") === "1";

  const FONT_STACKS = {
    system: '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif',
    modern: '"Plus Jakarta Sans", "Inter", "Segoe UI", Roboto, sans-serif',
    mono: '"SFMono-Regular", ui-monospace, "JetBrains Mono", Menlo, monospace',
    classic: 'Georgia, "Times New Roman", serif'
  };

  function contrastColor(hex) {
    if (!/^#[0-9a-f]{6}$/i.test(hex || "")) return "#ffffff";
    const r = parseInt(hex.slice(1, 3), 16);
    const g = parseInt(hex.slice(3, 5), 16);
    const b = parseInt(hex.slice(5, 7), 16);
    const yiq = (r * 299 + g * 587 + b * 114) / 1000;
    return yiq >= 165 ? "#0f172a" : "#ffffff";
  }

  function applyPortalConfig(pc) {
    if (!pc) return;
    const root = document.documentElement.style;
    if (pc.bg_color) root.setProperty("--bg", pc.bg_color);
    if (pc.surface_color) root.setProperty("--surface", pc.surface_color);
    if (pc.border_color) root.setProperty("--border", pc.border_color);
    if (pc.text_color) root.setProperty("--text", pc.text_color);
    if (pc.muted_color) root.setProperty("--muted", pc.muted_color);
    if (pc.accent_color) {
      root.setProperty("--primary", pc.accent_color);
      root.setProperty("--primary-fg", contrastColor(pc.accent_color));
    }
    if (typeof pc.radius_px === "number") {
      root.setProperty("--radius", Math.max(0, Math.min(28, pc.radius_px)) + "px");
    }
    root.setProperty("--font-family", FONT_STACKS[pc.font_style] || FONT_STACKS.system);

    const title = pc.title || "Piso WiFi";
    $("portal-title").textContent = title;
    document.title = title;

    const subEl = $("portal-subtitle");
    if (subEl) {
      const sub = (pc.subtitle || "").trim();
      subEl.textContent = sub;
      subEl.classList.toggle("hidden", !sub);
    }

    const annEl = $("announcement");
    const annBody = $("announcement-body");
    const ann = (pc.announcement || "").trim();
    if (annBody) annBody.textContent = ann;
    else annEl.textContent = ann;
    annEl.className = "announcement";
    if (pc.announcement_tone) annEl.classList.add("tone-" + pc.announcement_tone);
    if (!ann) annEl.classList.add("hidden");

    $("btn-insert-coin").textContent = (pc.insert_coin_label || "").trim() || "Insert Coin";
    const infoCard = $("user-info-card");
    if (infoCard) infoCard.classList.toggle("hidden", pc.show_user_info === false);
    $("rates-card").classList.toggle("hidden", pc.show_rates === false);
    $("voucher-form").classList.toggle("hidden", pc.show_voucher_input === false);

    const footerEl = $("portal-footer");
    if (footerEl) {
      const ft = (pc.footer_text || "").trim();
      footerEl.textContent = ft;
      footerEl.classList.toggle("hidden", !ft);
    }

    const styleEl = $("portal-custom-css");
    if (styleEl) styleEl.textContent = pc.custom_css || "";

    state.settings = Object.assign({}, state.settings || {}, {
      portal_title: title,
      portal_announcement: ann,
      allow_pause: pc.allow_pause !== false
    });
    if (state.user) renderUser();
  }

  let internetPollTimer = null;

  function isInternetDown() {
    return Boolean(state.internet && !state.internet.checking && state.internet.online === false);
  }

  function syncInternetControls() {
    const down = isInternetDown();
    const banned = Boolean(state.user && state.user.status === "banned");

    const coinBtn = $("btn-insert-coin");
    if (coinBtn) {
      coinBtn.disabled = banned || down;
      coinBtn.title = down ? "Unavailable while internet is down" : "";
    }

    const redeemBtn = $("btn-voucher-redeem");
    const voucherInput = $("voucher-input");
    if (redeemBtn) {
      redeemBtn.disabled = down;
      redeemBtn.title = down ? "Unavailable while internet is down" : "";
    }
    if (voucherInput) {
      voucherInput.disabled = down;
      voucherInput.placeholder = down ? "Unavailable while internet is down" : "Enter voucher code";
    }

    const resumeBtn = $("btn-resume");
    if (resumeBtn) {
      resumeBtn.disabled = down;
      resumeBtn.title = down ? "Unavailable while internet is down" : "";
    }

    const modal = $("coin-modal");
    if (down && !isPreview && modal && !modal.classList.contains("hidden")) {
      closeCoinPanel();
      showToast("Internet is down — coin deposit disabled");
    }
  }

  function renderInternetStatus(net) {
    state.internet = net || null;
    const pill = $("internet-indicator");
    const label = $("internet-label");
    if (pill && label) {
      if (!net || net.checking) {
        pill.className = "net-pill net-checking";
        label.textContent = "Checking...";
        pill.title = "Checking internet connectivity";
      } else if (net.online) {
        pill.className = "net-pill net-up";
        label.textContent = "Internet Up";
        pill.title = net.latency_ms ? `Internet online (${net.latency_ms} ms)` : "Internet online";
      } else {
        pill.className = "net-pill net-down";
        label.textContent = "Internet Down";
        pill.title = "Upstream WAN connectivity unreachable";
      }
    }
    syncInternetControls();
  }

  async function pollInternetStatus() {
    if (isPreview) return;
    const wasDown = isInternetDown();
    try {
      const res = await fetch("/api/portal/internet");
      if (res.ok) {
        const next = await res.json();
        renderInternetStatus(next);
        if (wasDown && next.online && state.user && state.user.status === "paused" && state.user.auto_paused_outage) {
          await identify();
        }
      }
    } catch {
      renderInternetStatus({ online: false, checking: false });
    }
  }

  async function identify() {
    if (isPreview) {
      state = {
        user: {
          id: 1042,
          public_id: "k7m2p9",
          display_name: "Mobile Preview",
          status: "active",
          remaining_seconds: 5420,
          current_mac: "AA:BB:CC:DD:EE:01",
          current_ip: "10.0.0.42",
          device_model: "Mobile Preview",
          total_paid_php: 15,
          is_vip: false
        },
        rates: [
          { amount_php: 1, duration_seconds: 600, label: "10 mins" },
          { amount_php: 5, duration_seconds: 3600, label: "1 hr" },
          { amount_php: 10, duration_seconds: 9000, label: "2.5 hrs" },
          { amount_php: 20, duration_seconds: 21600, label: "6 hrs" }
        ],
        subvendos: [],
        dev_mode: false,
        settings: { allow_pause: true }
      };
      try {
        const res = await fetch("/api/portal/config");
        if (res.ok) applyPortalConfig(await res.json());
      } catch {}
      renderInternetStatus({ online: true, latency_ms: 18 });
      renderUser();
      renderRates();
      renderVendos();
      if (window.parent && window.parent !== window) {
        window.parent.postMessage({ type: "piso-portal-preview-ready" }, "*");
      }
      return;
    }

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
    applyPortalConfig((state.settings && state.settings.portal) || {
      title: state.settings.portal_title,
      announcement: state.settings.portal_announcement,
      allow_pause: state.settings.allow_pause
    });
    $("dev-panel").classList.toggle("hidden", !state.dev_mode);
    renderInternetStatus(state.internet);
    clearInterval(internetPollTimer);
    internetPollTimer = setInterval(pollInternetStatus, 15000);
    renderUser();
    renderRates();
    renderVendos();
    connectWS(state.user.device_token);
    if (state.auto_resumed) {
      showToast("Internet restored — session resumed!");
    } else if (state.match_tier === "token" || state.match_tier === "fingerprint") {
      showToast(`Session synced (${state.match_tier})`);
    }
  }

  window.addEventListener("message", (ev) => {
    if (!isPreview || !ev.data || ev.data.type !== "piso-portal-preview") return;
    applyPortalConfig(ev.data.config);
  });

  async function copyText(text) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      try {
        await navigator.clipboard.writeText(text);
        return true;
      } catch {}
    }
    try {
      const ta = document.createElement("textarea");
      ta.value = text;
      ta.setAttribute("readonly", "");
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      const ok = document.execCommand("copy");
      ta.remove();
      return ok;
    } catch {
      return false;
    }
  }

  let copyResetTimer = null;
  const copyBtn = $("btn-copy-user-info");
  if (copyBtn) {
    copyBtn.addEventListener("click", async () => {
      const uid = ($("user-info-id")?.textContent || "").trim();
      const mac = ($("user-info-mac")?.textContent || "").trim();
      const lines = [];
      if (uid && uid !== "—") lines.push("User ID: " + uid);
      if (mac && mac !== "—") lines.push("MAC: " + mac);
      if (lines.length === 0) return;

      const ok = await copyText(lines.join("\n"));
      if (!ok) {
        showToast("Copy unavailable");
        return;
      }
      const lbl = copyBtn.querySelector(".copy-label");
      copyBtn.classList.add("copied");
      if (lbl) lbl.textContent = "Copied";
      clearTimeout(copyResetTimer);
      copyResetTimer = setTimeout(() => {
        copyBtn.classList.remove("copied");
        if (lbl) lbl.textContent = "Copy";
      }, 1000);
    });
  }

  $("vendo-select").addEventListener("change", (e) => { activeVendo = e.target.value; });

  $("btn-insert-coin").addEventListener("click", async () => {
    if (isPreview) { showToast("Preview mode — live coins disabled"); return; }
    if (isInternetDown()) { showToast("Internet is currently down"); return; }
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
    if (isPreview) { showToast("Preview mode — pause disabled"); return; }
    const res = await fetch("/api/portal/pause", { method: "POST" });
    const data = await res.json();
    if (data.user) { state.user = data.user; renderUser(); }
  });

  $("btn-resume").addEventListener("click", async () => {
    if (isPreview) { showToast("Preview mode — resume disabled"); return; }
    if (isInternetDown()) { showToast("Internet is currently down"); return; }
    const res = await fetch("/api/portal/resume", { method: "POST" });
    const data = await res.json();
    if (!res.ok) {
      showToast(data.error || "Unable to resume");
      return;
    }
    if (data.user) { state.user = data.user; renderUser(); }
  });

  $("voucher-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    if (isPreview) { showToast("Preview mode — voucher disabled"); return; }
    if (isInternetDown()) { showToast("Internet is currently down"); return; }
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
