(function () {
  const $ = (id) => document.getElementById(id);
  let currentTab = "overview";

  async function api(url, opts = {}) {
    const res = await fetch(url, {
      headers: { "Content-Type": "application/json" },
      ...opts
    });
    const data = await res.json().catch(() => ({}));
    if (res.status === 401 && url !== "/api/admin/login") {
      showLogin();
      throw new Error("Unauthorized");
    }
    if (!res.ok) throw new Error(data.error || "Request failed");
    return data;
  }

  function fmtSec(sec) {
    sec = Math.max(0, sec || 0);
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = sec % 60;
    return `${h}h ${m}m ${s}s`;
  }

  function showLogin() {
    $("login-view").classList.remove("hidden");
    $("app-view").classList.add("hidden");
  }

  function showApp() {
    $("login-view").classList.add("hidden");
    $("app-view").classList.remove("hidden");
    loadTab(currentTab);
  }

  $("login-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    $("login-err").classList.add("hidden");
    try {
      await api("/api/admin/login", {
        method: "POST",
        body: JSON.stringify({ username: $("login-user").value, password: $("login-pass").value })
      });
      showApp();
    } catch (err) {
      $("login-err").textContent = err.message;
      $("login-err").classList.remove("hidden");
    }
  });

  $("btn-logout").addEventListener("click", async () => {
    await api("/api/admin/logout", { method: "POST" });
    showLogin();
  });

  $("nav").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-tab]");
    if (!btn) return;
    currentTab = btn.dataset.tab;
    document.querySelectorAll("#nav button").forEach((b) => b.classList.toggle("active", b === btn));
    document.querySelectorAll(".tab").forEach((t) => t.classList.toggle("hidden", t.id !== "tab-" + currentTab));
    loadTab(currentTab);
  });

  async function loadTab(tab) {
    if (tab === "overview") return loadOverview();
    if (tab === "users") return loadUsers();
    if (tab === "rates") return loadRates();
    if (tab === "vouchers") return loadVouchers();
    if (tab === "subvendos") return loadVendos();
    if (tab === "sales") return loadSales();
    if (tab === "qos") return loadQoS();
    if (tab === "settings") return loadSettings();
  }

  async function loadOverview() {
    const data = await api("/api/admin/overview");
    const s = data.stats;
    $("stats-grid").innerHTML = [
      ["Active Users", s.active_users],
      ["Paused Users", s.paused_users],
      ["Today Sales", "₱" + s.today_sales_php],
      ["Total Sales", "₱" + s.total_sales_php],
      ["Sub-Vendos Online", `${s.online_vendos} / ${s.total_vendos}`],
      ["Unused Vouchers", s.unused_vouchers]
    ].map(([k, v]) => `<div class="stat-box"><div class="k">${k}</div><div class="v">${v}</div></div>`).join("");
    $("net-info").textContent = JSON.stringify(data.network, null, 2);
  }

  async function loadUsers() {
    const q = $("user-search").value.trim();
    const data = await api("/api/admin/users?q=" + encodeURIComponent(q));
    $("users-tbody").innerHTML = (data.users || []).map((u) => `
      <tr>
        <td>
          <strong>${escapeHTML(u.display_name || "Device")}</strong>
          <div class="muted">${escapeHTML(u.device_model || u.dhcp_hostname || "-")}</div>
        </td>
        <td><span class="pill pill-${u.status}">${u.is_vip ? "VIP" : u.status}</span></td>
        <td>${u.is_vip ? "Unlimited" : fmtSec(u.remaining_seconds)}</td>
        <td>
          <code>${escapeHTML(u.current_mac || "-")}</code>
          <div class="muted">${u.mac_count || 1} MAC(s) • ${escapeHTML(u.current_ip || "")}</div>
        </td>
        <td>₱${u.total_spent_php}</td>
        <td class="actions-cell">
          <button class="btn btn-sm" onclick="renameUser(${u.id}, '${escapeAttr(u.display_name)}')">Rename</button>
          <button class="btn btn-sm" onclick="addTime(${u.id})">+/- Time</button>
          <button class="btn btn-sm" onclick="togglePause(${u.id}, '${u.status}')">${u.status === "active" ? "Pause" : "Resume"}</button>
          <button class="btn btn-sm" onclick="toggleVIP(${u.id}, ${u.is_vip}, '${escapeAttr(u.display_name)}', '${escapeAttr(u.notes)}', ${u.multi_device}, ${u.up_kbps}, ${u.down_kbps})">${u.is_vip ? "Un-VIP" : "VIP"}</button>
          <button class="btn btn-sm" onclick="mergeUser(${u.id})">Merge</button>
          <button class="btn btn-sm btn-danger" onclick="toggleBan(${u.id}, ${u.status === "banned"})">${u.status === "banned" ? "Unban" : "Ban"}</button>
        </td>
      </tr>
    `).join("");
  }

  $("user-search").addEventListener("input", () => loadUsers());

  window.renameUser = async (id, cur) => {
    const name = prompt("New display name:", cur);
    if (name === null) return;
    const res = await api("/api/admin/users/" + id);
    const u = res.user;
    await api("/api/admin/users/" + id, {
      method: "PATCH",
      body: JSON.stringify({ display_name: name, notes: u.notes, is_vip: u.is_vip, multi_device: u.multi_device, up_kbps: u.up_kbps, down_kbps: u.down_kbps })
    });
    loadUsers();
  };

  window.addTime = async (id) => {
    const mins = prompt("Minutes to add (negative to deduct):", "60");
    if (!mins) return;
    await api(`/api/admin/users/${id}/time`, {
      method: "POST",
      body: JSON.stringify({ delta_seconds: parseInt(mins, 10) * 60, note: "Admin adjustment" })
    });
    loadUsers();
  };

  window.togglePause = async (id, status) => {
    await api(`/api/admin/users/${id}/${status === "active" ? "pause" : "resume"}`, { method: "POST" });
    loadUsers();
  };

  window.toggleVIP = async (id, isVIP, displayName, notes, multi, up, down) => {
    await api("/api/admin/users/" + id, {
      method: "PATCH",
      body: JSON.stringify({ display_name: displayName, notes, is_vip: !isVIP, multi_device: multi, up_kbps: up, down_kbps: down })
    });
    loadUsers();
  };

  window.toggleBan = async (id, isBanned) => {
    await api(`/api/admin/users/${id}/ban`, { method: "POST", body: JSON.stringify({ banned: !isBanned }) });
    loadUsers();
  };

  window.mergeUser = async (sourceID) => {
    const target = prompt(`Merge User #${sourceID} INTO which Target User ID? (Enter Target User ID)`);
    if (!target) return;
    await api("/api/admin/users/merge", {
      method: "POST",
      body: JSON.stringify({ target_user_id: parseInt(target, 10), source_user_id: sourceID })
    });
    loadUsers();
  };

  async function loadRates() {
    const data = await api("/api/admin/rates");
    $("rates-tbody").innerHTML = (data.rates || []).map((r) => `
      <tr>
        <td>₱${r.amount_php}</td>
        <td>${fmtSec(r.duration_seconds)}</td>
        <td>${escapeHTML(r.label)}</td>
        <td>${r.up_kbps}/${r.down_kbps} Kbps</td>
        <td><button class="btn btn-sm btn-danger" onclick="delRate(${r.id})">Delete</button></td>
      </tr>
    `).join("");
  }

  $("rate-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    await api("/api/admin/rates", {
      method: "POST",
      body: JSON.stringify({
        amount_php: parseInt($("rate-php").value, 10),
        duration_seconds: parseInt($("rate-mins").value, 10) * 60,
        label: $("rate-label").value.trim(),
        up_kbps: 5000,
        down_kbps: parseInt($("rate-down").value, 10) || 15000,
        allow_pause: true
      })
    });
    e.target.reset();
    loadRates();
  });

  window.delRate = async (id) => { await api("/api/admin/rates/" + id, { method: "DELETE" }); loadRates(); };

  async function loadVouchers() {
    const data = await api("/api/admin/vouchers");
    $("vouchers-tbody").innerHTML = (data.vouchers || []).map((v) => `
      <tr>
        <td><code>${escapeHTML(v.code)}</code></td>
        <td>${fmtSec(v.duration_seconds)}</td>
        <td>${v.redeemed_at ? `<span class="pill pill-idle">Redeemed</span>` : `<span class="pill pill-active">Unused</span>`}</td>
        <td><button class="btn btn-sm btn-danger" onclick="delVoucher(${v.id})">Delete</button></td>
      </tr>
    `).join("");
  }

  $("voucher-gen-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    await api("/api/admin/vouchers", {
      method: "POST",
      body: JSON.stringify({
        count: parseInt($("v-count").value, 10) || 1,
        duration_seconds: parseInt($("v-mins").value, 10) * 60,
        prefix: $("v-prefix").value.trim() || "PISO-"
      })
    });
    loadVouchers();
  });

  window.delVoucher = async (id) => { await api("/api/admin/vouchers/" + id, { method: "DELETE" }); loadVouchers(); };

  async function loadVendos() {
    const data = await api("/api/admin/subvendos");
    $("vendos-tbody").innerHTML = (data.subvendos || []).map((sv) => `
      <tr>
        <td><span class="pill ${sv.online ? "pill-online" : "pill-offline"}">${sv.online ? "Online" : "Offline"}</span></td>
        <td><strong>${escapeHTML(sv.name)}</strong><div class="muted">${escapeHTML(sv.code)}</div></td>
        <td>${escapeHTML(sv.location || "-")}</td>
        <td>${escapeHTML(sv.last_ip || "-")} ${sv.rssi ? `(${sv.rssi} dBm)` : ""}</td>
        <td><code>${escapeHTML(sv.secret)}</code></td>
        <td><button class="btn btn-sm btn-danger" onclick="delVendo(${sv.id})">Delete</button></td>
      </tr>
    `).join("");
  }

  $("vendo-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    await api("/api/admin/subvendos", {
      method: "POST",
      body: JSON.stringify({
        name: $("sv-name").value.trim(),
        code: $("sv-code").value.trim(),
        location: $("sv-loc").value.trim(),
        enabled: true
      })
    });
    e.target.reset();
    loadVendos();
  });

  window.delVendo = async (id) => { await api("/api/admin/subvendos/" + id, { method: "DELETE" }); loadVendos(); };

  async function loadSales() {
    const data = await api("/api/admin/transactions");
    $("sales-tbody").innerHTML = (data.transactions || []).map((t) => `
      <tr>
        <td>${new Date(t.created_at).toLocaleString()}</td>
        <td>${escapeHTML(t.user_name || "#" + t.user_id)}</td>
        <td>${escapeHTML(t.type)}</td>
        <td>${escapeHTML(t.subvendo_code || "-")}</td>
        <td>₱${t.amount_php}</td>
        <td>${fmtSec(t.seconds_delta)}</td>
        <td>${escapeHTML(t.note)}</td>
      </tr>
    `).join("");
  }

  async function loadQoS() {
    const data = await api("/api/admin/qos");
    const q = data.qos || {};
    $("qos-enabled").checked = !!q.enabled;
    $("qos-down").value = q.isp_down_mbps || 100;
    $("qos-up").value = q.isp_up_mbps || 100;
    $("qos-bulk").value = q.bulk_threshold_mb || 10;
    $("qos-web-boost").checked = q.interactive_web_boost !== false;
    $("qos-mss").checked = q.mss_clamping !== false;
    $("qos-udp").value = q.custom_udp_ports || "";
    $("qos-tcp").value = q.custom_tcp_ports || "";

    const activeSet = new Set(q.game_presets || []);
    $("qos-presets").innerHTML = (data.presets || []).map((p) => {
      const ports = [...(p.udp_ports || []).map((x) => "UDP " + x), ...(p.tcp_ports || []).map((x) => "TCP " + x)].join(", ");
      return `
        <label class="check-item">
          <input type="checkbox" name="qos-preset" value="${escapeAttr(p.id)}" ${activeSet.has(p.id) ? "checked" : ""}>
          <div>
            <div><strong>${escapeHTML(p.name)}</strong></div>
            <div class="ports">${escapeHTML(ports)}</div>
          </div>
        </label>`;
    }).join("");
  }

  $("qos-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const msg = $("qos-msg");
    msg.textContent = "Applying...";
    msg.className = "muted";
    const selected = Array.from(document.querySelectorAll('input[name="qos-preset"]:checked')).map((el) => el.value);
    try {
      await api("/api/admin/qos", {
        method: "PUT",
        body: JSON.stringify({
          enabled: $("qos-enabled").checked,
          isp_down_mbps: parseInt($("qos-down").value, 10) || 100,
          isp_up_mbps: parseInt($("qos-up").value, 10) || 100,
          bulk_threshold_mb: parseInt($("qos-bulk").value, 10) || 10,
          interactive_web_boost: $("qos-web-boost").checked,
          mss_clamping: $("qos-mss").checked,
          game_presets: selected,
          custom_udp_ports: $("qos-udp").value.trim(),
          custom_tcp_ports: $("qos-tcp").value.trim()
        })
      });
      msg.textContent = "Applied live to nftables + CAKE!";
      msg.className = "ok-msg";
    } catch (err) {
      msg.textContent = err.message;
      msg.className = "err";
    }
  });

  async function loadSettings() {
    const data = await api("/api/admin/settings");
    $("set-title").value = data.settings.portal_title || "Piso WiFi";
    $("set-announce").value = data.settings.portal_announcement || "";
    $("set-pause").value = data.settings.allow_pause || "true";
    $("set-up").value = data.config.session.default_up_kbps;
    $("set-down").value = data.config.session.default_down_kbps;
  }

  $("settings-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    await api("/api/admin/settings", {
      method: "PUT",
      body: JSON.stringify({
        portal_title: $("set-title").value,
        portal_announcement: $("set-announce").value,
        allow_pause: $("set-pause").value,
        default_up_kbps: parseInt($("set-up").value, 10),
        default_down_kbps: parseInt($("set-down").value, 10),
        new_password: $("set-pw").value
      })
    });
    $("set-pw").value = "";
    alert("Settings saved.");
  });

  function escapeHTML(s) {
    return String(s || "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }
  function escapeAttr(s) {
    return String(s || "").replace(/'/g, "\\'");
  }

  // Check if already logged in
  api("/api/admin/overview").then(() => showApp()).catch(() => showLogin());
})();
