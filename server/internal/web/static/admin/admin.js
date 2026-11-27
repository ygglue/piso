(function () {
  const $ = (id) => document.getElementById(id);
  let currentTab = "overview";
  let userFilter = "all";
  let voucherFilter = "all";
  let cachedUsers = [];
  let cachedVouchers = [];

  function icon(name, cls = "") {
    return `<svg class="icon ${cls}" aria-hidden="true"><use href="/admin/icons.svg?v=3#ph-${name}"></use></svg>`;
  }

  function escapeHTML(s) {
    return String(s || "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }
  function escapeAttr(s) {
    return String(s || "").replace(/'/g, "\\'");
  }

  function showToast(msg, kind = "success") {
    const stack = $("toast-stack");
    const item = document.createElement("div");
    item.className = `toast-item toast-${kind}`;
    const ic = kind === "error" ? "x-circle-fill" : kind === "info" ? "warning-fill" : "check-circle-fill";
    const col = kind === "error" ? "var(--danger)" : kind === "info" ? "var(--accent)" : "var(--success)";
    item.innerHTML = `<span style="color:${col}">${icon(ic)}</span><span>${escapeHTML(msg)}</span>`;
    stack.appendChild(item);
    setTimeout(() => { item.remove(); }, 3400);
  }

  function copyText(text, label) {
    const ok = () => showToast(`Copied ${label}`);
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(ok).catch(() => fallbackCopy(text, ok));
      return;
    }
    fallbackCopy(text, ok);
  }

  function fallbackCopy(text, cb) {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand("copy"); if (cb) cb(); } catch {}
    ta.remove();
  }

  function closeModal() {
    const bd = $("modal-backdrop");
    bd.classList.add("hidden");
    bd.innerHTML = "";
  }

  function openModal({ title, iconName = "pencil-simple-fill", bodyHTML, submitLabel = "Save", submitClass = "btn-primary", onSubmit }) {
    const bd = $("modal-backdrop");
    bd.innerHTML = `
      <form id="active-modal-form" class="modal-card">
        <div class="modal-head">
          <div class="modal-title">${icon(iconName)} <span>${escapeHTML(title)}</span></div>
          <button type="button" id="modal-close-x" class="btn btn-icon">${icon("x-fill", "icon-sm")}</button>
        </div>
        ${bodyHTML}
        <div class="modal-foot">
          <button type="button" id="modal-cancel" class="btn">Cancel</button>
          <button type="submit" class="btn ${submitClass}">${escapeHTML(submitLabel)}</button>
        </div>
      </form>`;
    bd.classList.remove("hidden");
    $("modal-close-x").onclick = closeModal;
    $("modal-cancel").onclick = closeModal;
    bd.onclick = (e) => { if (e.target === bd) closeModal(); };
    $("active-modal-form").onsubmit = async (e) => {
      e.preventDefault();
      try {
        await onSubmit();
        closeModal();
      } catch (err) {
        showToast(err.message, "error");
      }
    };
  }

  function confirmDialog({ title, message, confirmLabel = "Confirm", danger = false, onConfirm }) {
    openModal({
      title,
      iconName: danger ? "warning-fill" : "check-circle-fill",
      bodyHTML: `<p class="muted" style="font-size:0.85rem;color:var(--text)">${escapeHTML(message)}</p>`,
      submitLabel: confirmLabel,
      submitClass: danger ? "btn-danger-solid" : "btn-primary",
      onSubmit: onConfirm
    });
  }

  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") {
      closeModal();
      closeRowMenu();
    }
  });

  let activeMenuBtn = null;
  function closeRowMenu() {
    const menu = $("row-menu");
    if (!menu) return;
    menu.classList.add("hidden");
    menu.innerHTML = "";
    activeMenuBtn = null;
  }

  document.addEventListener("click", (e) => {
    const menu = $("row-menu");
    if (!menu || menu.classList.contains("hidden")) return;
    if (menu.contains(e.target) || (activeMenuBtn && activeMenuBtn.contains(e.target))) return;
    closeRowMenu();
  });
  window.addEventListener("scroll", closeRowMenu, true);
  window.addEventListener("resize", closeRowMenu);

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
    return `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
  }

  function showLogin() {
    $("login-view").classList.remove("hidden");
    $("app-view").classList.add("hidden");
  }

  function showApp() {
    $("login-view").classList.add("hidden");
    $("app-view").classList.remove("hidden");
    loadSidebarMeta();
    loadTab(currentTab);
  }

  function closeMobileMenu() {
    $("sidebar").classList.remove("open");
    $("sidebar-overlay").classList.remove("open");
  }

  $("btn-mobile-menu").addEventListener("click", () => {
    $("sidebar").classList.add("open");
    $("sidebar-overlay").classList.add("open");
  });
  $("sidebar-overlay").addEventListener("click", closeMobileMenu);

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
    $("topbar-title").textContent = btn.dataset.title || btn.textContent.trim();
    if (btn.dataset.icon && $("mobile-menu-icon-use")) {
      $("mobile-menu-icon-use").setAttribute("href", "/admin/icons.svg?v=3#ph-" + btn.dataset.icon);
    }
    document.querySelectorAll("#nav button").forEach((b) => b.classList.toggle("active", b === btn));
    document.querySelectorAll(".tab").forEach((t) => t.classList.toggle("hidden", t.id !== "tab-" + currentTab));
    closeMobileMenu();
    loadTab(currentTab);
  });

  $("btn-refresh-tab").addEventListener("click", () => loadTab(currentTab));

  async function loadSidebarMeta() {
    try {
      const st = await api("/api/admin/system/status");
      $("sb-version").textContent = "v" + st.version + (st.dev_mode ? " • dev" : "");
    } catch {}
  }

  async function loadTab(tab) {
    if (tab === "overview") return loadOverview();
    if (tab === "users") return loadUsers();
    if (tab === "rates") return loadRates();
    if (tab === "vouchers") return loadVouchers();
    if (tab === "subvendos") return loadVendos();
    if (tab === "sales") return loadSales();
    if (tab === "qos") return loadQoS();
    if (tab === "settings") return loadSettings();
    if (tab === "system") return loadSystem();
    if (tab === "terminal") return openTerminalTab();
  }

  async function loadOverview() {
    const data = await api("/api/admin/overview");
    const s = data.stats;
    const n = data.network || {};

    $("topbar-status").textContent = `${s.active_users} active • ₱${s.today_sales_php} today`;
    $("sb-wan").textContent = n.wan_iface + (n.wan_vlan_id > 0 ? "." + n.wan_vlan_id : " DHCP");
    $("sb-lan").textContent = (n.lan_vlans && n.lan_vlans.length) ? n.lan_vlans.map((v) => "vlan." + v).join(" + ") : (n.lan_bridge || "br-lan");

    const cards = [
      ["Active Users", s.active_users, "pulse-fill", "tile-success"],
      ["Paused Users", s.paused_users, "pause-circle-fill", "tile-warning"],
      ["Today Sales", "₱" + s.today_sales_php, "coins-fill", "tile-accent"],
      ["Total Sales", "₱" + s.total_sales_php, "wallet-fill", "tile-accent"],
      ["Sub-Vendos Online", `${s.online_vendos} / ${s.total_vendos}`, "broadcast-fill", "tile-violet"],
      ["Unused Vouchers", s.unused_vouchers, "ticket-fill", "tile-warning"]
    ];
    $("stats-grid").innerHTML = cards.map(([k, v, ic, tile]) => `
      <div class="stat-box">
        <div><div class="k">${k}</div><div class="v">${v}</div></div>
        <div class="kpi-tile ${tile}">${icon(ic)}</div>
      </div>`).join("");

    const vlans = (n.lan_vlans && n.lan_vlans.length) ? n.lan_vlans.map((v) => "vlan." + v).join(", ") : "None";
    $("net-info").innerHTML = [
      ["Topology Mode", n.mode || "single_nic_vlan"],
      ["WAN Interface", n.wan_iface + (n.wan_vlan_id > 0 ? ` (VLAN ${n.wan_vlan_id})` : " (Untagged DHCP)")],
      ["LAN Bridge", `${n.lan_bridge || "br-lan"} (${n.lan_cidr || "10.0.0.1/22"})`],
      ["Bridged VLANs", vlans],
      ["Gateway IP", n.lan_gateway_ip || "10.0.0.1"],
      ["Total Profiles", String(s.total_users || 0)]
    ].map(([k, v]) => `<div class="net-item"><div class="k">${k}</div><div class="v">${escapeHTML(v)}</div></div>`).join("");
  }

  // --- Users & Devices ---
  $("user-filters").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-ufilter]");
    if (!btn) return;
    userFilter = btn.dataset.ufilter;
    document.querySelectorAll("#user-filters .filter-pill").forEach((b) => b.classList.toggle("active", b === btn));
    renderUsersTable();
  });

  $("user-search").addEventListener("input", () => loadUsers());

  async function loadUsers() {
    const q = $("user-search").value.trim();
    const data = await api("/api/admin/users?q=" + encodeURIComponent(q));
    cachedUsers = data.users || [];
    renderUsersTable();
  }

  function renderUsersTable() {
    const rows = cachedUsers.filter((u) => {
      if (userFilter === "all") return true;
      if (userFilter === "vip") return u.is_vip;
      return u.status === userFilter;
    });
    $("users-tbody").innerHTML = rows.map((u) => {
      const statusPill = u.is_vip
        ? `<span class="pill pill-vip">${icon("crown-simple-fill", "icon-sm")} VIP</span>`
        : `<span class="pill pill-${u.status}">${escapeHTML(u.status)}</span>`;
      const devIcon = u.is_vip ? `<span style="color:var(--violet)">${icon("crown-simple-fill", "icon-sm")}</span>` : icon("device-mobile-fill", "icon-sm");
      return `
        <tr>
          <td>
            <div class="user-cell">
              <div class="device-badge">${devIcon}</div>
              <div>
                <strong>${escapeHTML(u.display_name || "Device")}</strong>
                <div class="muted">${escapeHTML(u.device_model || u.dhcp_hostname || "-")}</div>
              </div>
            </div>
          </td>
          <td>${statusPill}</td>
          <td class="mono">${u.is_vip ? "Unlimited" : fmtSec(u.remaining_seconds)}</td>
          <td>
            <div class="mono">${escapeHTML(u.current_mac || "-")}</div>
            <div class="muted">${u.mac_count || 1} MAC(s) • ${escapeHTML(u.current_ip || "-")}</div>
          </td>
          <td class="mono">₱${u.total_spent_php}</td>
          <td class="actions-cell">
            <button class="btn btn-sm btn-icon" title="Actions" aria-haspopup="menu" onclick="openUserMenu(event, ${u.id})">${icon("dots-three-fill")}</button>
          </td>
        </tr>`;
    }).join("") || `<tr><td colspan="6" class="muted" style="text-align:center;padding:18px">No matching users</td></tr>`;
  }

  window.openUserMenu = (ev, id) => {
    ev.stopPropagation();
    const btn = ev.currentTarget;
    const menu = $("row-menu");
    if (activeMenuBtn === btn && !menu.classList.contains("hidden")) {
      closeRowMenu();
      return;
    }
    const u = cachedUsers.find((x) => x.id === id);
    if (!u) return;

    activeMenuBtn = btn;
    const isActive = u.status === "active";
    const isBanned = u.status === "banned";
    const safeName = escapeAttr(u.display_name);

    menu.innerHTML = `
      <button type="button" class="dropdown-item" data-act="edit">${icon("pencil-simple-fill", "icon-sm")}<span>Edit User</span></button>
      <button type="button" class="dropdown-item" data-act="time">${icon("clock-countdown-fill", "icon-sm")}<span>Adjust Time</span></button>
      <button type="button" class="dropdown-item" data-act="pause">${icon(isActive ? "pause-fill" : "play-fill", "icon-sm")}<span>${isActive ? "Pause Session" : "Resume Session"}</span></button>
      <button type="button" class="dropdown-item" data-act="merge">${icon("git-merge-fill", "icon-sm")}<span>Merge Profile</span></button>
      <div class="dropdown-divider"></div>
      <button type="button" class="dropdown-item dropdown-item-danger" data-act="ban">${icon("prohibit-fill", "icon-sm")}<span>${isBanned ? "Unban User" : "Ban User"}</span></button>
    `;

    menu.classList.remove("hidden");
    const rect = btn.getBoundingClientRect();
    const mw = menu.offsetWidth || 170;
    const mh = menu.offsetHeight || 190;
    let left = Math.max(8, rect.right - mw);
    let top = rect.bottom + 4;
    if (top + mh > window.innerHeight - 10) {
      top = Math.max(8, rect.top - mh - 4);
    }
    menu.style.left = left + "px";
    menu.style.top = top + "px";

    menu.querySelectorAll(".dropdown-item").forEach((item) => {
      item.onclick = () => {
        const act = item.dataset.act;
        closeRowMenu();
        if (act === "edit") editUserModal(u.id);
        else if (act === "time") adjustTimeModal(u.id, safeName);
        else if (act === "pause") togglePause(u.id, u.status);
        else if (act === "merge") mergeUserModal(u.id, safeName);
        else if (act === "ban") toggleBan(u.id, isBanned, safeName);
      };
    });
  };

  window.editUserModal = async (id) => {
    const res = await api("/api/admin/users/" + id);
    const u = res.user;
    openModal({
      title: `Edit ${u.display_name || "Device"}`,
      iconName: "pencil-simple-fill",
      bodyHTML: `
        <label class="field-label">Display Name<input id="m-name" type="text" value="${escapeHTML(u.display_name)}" required></label>
        <div class="form-row">
          <label class="field-label" style="flex:1">Upload Cap (Kbps, 0=default)<input id="m-up" type="number" min="0" value="${u.up_kbps || 0}"></label>
          <label class="field-label" style="flex:1">Download Cap (Kbps)<input id="m-down" type="number" min="0" value="${u.down_kbps || 0}"></label>
        </div>
        <label class="field-label">Notes<input id="m-notes" type="text" value="${escapeHTML(u.notes)}"></label>
        <label class="toggle-row"><span>VIP Unlimited Access</span><input id="m-vip" type="checkbox" ${u.is_vip ? "checked" : ""}></label>
        <label class="toggle-row"><span>Allow Multi-Device</span><input id="m-multi" type="checkbox" ${u.multi_device ? "checked" : ""}></label>
      `,
      onSubmit: async () => {
        await api("/api/admin/users/" + id, {
          method: "PATCH",
          body: JSON.stringify({
            display_name: $("m-name").value.trim(),
            notes: $("m-notes").value.trim(),
            is_vip: $("m-vip").checked,
            multi_device: $("m-multi").checked,
            up_kbps: parseInt($("m-up").value, 10) || 0,
            down_kbps: parseInt($("m-down").value, 10) || 0
          })
        });
        showToast("User updated");
        loadUsers();
      }
    });
  };

  window.adjustTimeModal = (id, name) => {
    openModal({
      title: `Adjust Time • ${name || "User"}`,
      iconName: "clock-countdown-fill",
      bodyHTML: `
        <div class="quick-chips">
          <button type="button" class="btn btn-sm" onclick="document.getElementById('m-mins').value=15">+15m</button>
          <button type="button" class="btn btn-sm" onclick="document.getElementById('m-mins').value=30">+30m</button>
          <button type="button" class="btn btn-sm" onclick="document.getElementById('m-mins').value=60">+1h</button>
          <button type="button" class="btn btn-sm" onclick="document.getElementById('m-mins').value=180">+3h</button>
          <button type="button" class="btn btn-sm btn-danger" onclick="document.getElementById('m-mins').value=-30">-30m</button>
        </div>
        <label class="field-label">Minutes (negative to deduct)<input id="m-mins" type="number" value="60" required></label>
        <label class="field-label">Note<input id="m-time-note" type="text" value="Admin adjustment"></label>
      `,
      submitLabel: "Apply Time",
      onSubmit: async () => {
        const mins = parseInt($("m-mins").value, 10);
        if (!mins) throw new Error("Enter non-zero minutes");
        await api(`/api/admin/users/${id}/time`, {
          method: "POST",
          body: JSON.stringify({ delta_seconds: mins * 60, note: $("m-time-note").value.trim() })
        });
        showToast("Time updated");
        loadUsers();
      }
    });
  };

  window.mergeUserModal = (sourceID, name) => {
    const options = cachedUsers
      .filter((u) => u.id !== sourceID)
      .map((u) => `<option value="${u.id}">#${u.id} • ${escapeHTML(u.display_name || "Device")} (${escapeHTML(u.current_mac || "-")}) • ${fmtSec(u.remaining_seconds)}</option>`)
      .join("");
    if (!options) {
      showToast("Need at least 2 user profiles to merge", "info");
      return;
    }
    openModal({
      title: `Merge "${name || "#" + sourceID}"`,
      iconName: "git-merge-fill",
      bodyHTML: `
        <p class="muted">Combines remaining time, spend, MAC history, and logs into the selected target profile.</p>
        <label class="field-label">Target Profile<select id="m-merge-target">${options}</select></label>
      `,
      submitLabel: "Merge Profiles",
      onSubmit: async () => {
        await api("/api/admin/users/merge", {
          method: "POST",
          body: JSON.stringify({ target_user_id: parseInt($("m-merge-target").value, 10), source_user_id: sourceID })
        });
        showToast("Profiles merged");
        loadUsers();
      }
    });
  };

  window.togglePause = async (id, status) => {
    try {
      await api(`/api/admin/users/${id}/${status === "active" ? "pause" : "resume"}`, { method: "POST" });
      showToast(status === "active" ? "Session paused" : "Session resumed");
      loadUsers();
    } catch (err) {
      showToast(err.message, "error");
    }
  };

  window.toggleBan = (id, isBanned, name) => {
    confirmDialog({
      title: isBanned ? `Unban ${name}?` : `Ban ${name}?`,
      message: isBanned ? "This device will be allowed to connect again." : "This device will be blocked across randomized MAC rotations.",
      confirmLabel: isBanned ? "Unban" : "Ban User",
      danger: !isBanned,
      onConfirm: async () => {
        await api(`/api/admin/users/${id}/ban`, { method: "POST", body: JSON.stringify({ banned: !isBanned }) });
        showToast(isBanned ? "User unbanned" : "User banned");
        loadUsers();
      }
    });
  };

  // --- Rates ---
  async function loadRates() {
    const data = await api("/api/admin/rates");
    $("rates-tbody").innerHTML = (data.rates || []).map((r) => `
      <tr>
        <td class="mono"><strong>₱${r.amount_php}</strong></td>
        <td class="mono">${fmtSec(r.duration_seconds)}</td>
        <td>${escapeHTML(r.label)}</td>
        <td class="mono">${r.up_kbps}/${r.down_kbps} Kbps</td>
        <td><button class="btn btn-sm btn-icon btn-danger" onclick="delRate(${r.id})">${icon("trash-fill", "icon-sm")}</button></td>
      </tr>`).join("");
  }

  $("rate-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    try {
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
      $("rate-down").value = 15000;
      showToast("Rate saved");
      loadRates();
    } catch (err) {
      showToast(err.message, "error");
    }
  });

  window.delRate = (id) => confirmDialog({
    title: "Delete Rate?",
    message: "Remove this peso-to-time tier?",
    confirmLabel: "Delete",
    danger: true,
    onConfirm: async () => {
      await api("/api/admin/rates/" + id, { method: "DELETE" });
      showToast("Rate deleted");
      loadRates();
    }
  });

  // --- Vouchers ---
  $("voucher-filters").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-vfilter]");
    if (!btn) return;
    voucherFilter = btn.dataset.vfilter;
    document.querySelectorAll("#voucher-filters .filter-pill").forEach((b) => b.classList.toggle("active", b === btn));
    renderVouchersTable();
  });

  async function loadVouchers() {
    const data = await api("/api/admin/vouchers");
    cachedVouchers = data.vouchers || [];
    renderVouchersTable();
  }

  function renderVouchersTable() {
    const list = cachedVouchers.filter((v) => {
      if (voucherFilter === "unused") return !v.redeemed_at;
      if (voucherFilter === "redeemed") return !!v.redeemed_at;
      return true;
    });
    $("vouchers-tbody").innerHTML = list.map((v) => `
      <tr>
        <td>
          <span class="mono" style="font-weight:700">${escapeHTML(v.code)}</span>
          <button class="btn btn-sm btn-icon" style="margin-left:6px" title="Copy Code" onclick="copyVal('${escapeAttr(v.code)}', 'voucher code')">${icon("copy-fill", "icon-sm")}</button>
        </td>
        <td class="mono">${fmtSec(v.duration_seconds)}</td>
        <td>${v.redeemed_at ? `<span class="pill pill-idle">Redeemed</span>` : `<span class="pill pill-active">Unused</span>`}</td>
        <td><button class="btn btn-sm btn-icon btn-danger" onclick="delVoucher(${v.id})">${icon("trash-fill", "icon-sm")}</button></td>
      </tr>`).join("") || `<tr><td colspan="4" class="muted" style="text-align:center;padding:18px">No vouchers</td></tr>`;
  }

  $("voucher-gen-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    try {
      await api("/api/admin/vouchers", {
        method: "POST",
        body: JSON.stringify({
          count: parseInt($("v-count").value, 10) || 1,
          duration_seconds: parseInt($("v-mins").value, 10) * 60,
          prefix: $("v-prefix").value.trim() || "PISO-"
        })
      });
      showToast("Vouchers generated");
      loadVouchers();
    } catch (err) {
      showToast(err.message, "error");
    }
  });

  window.delVoucher = (id) => confirmDialog({
    title: "Delete Voucher?",
    message: "This voucher code will no longer work.",
    confirmLabel: "Delete",
    danger: true,
    onConfirm: async () => {
      await api("/api/admin/vouchers/" + id, { method: "DELETE" });
      showToast("Voucher deleted");
      loadVouchers();
    }
  });

  // --- Sub-Vendos ---
  async function loadVendos() {
    const data = await api("/api/admin/subvendos");
    $("vendos-tbody").innerHTML = (data.subvendos || []).map((sv) => `
      <tr>
        <td><span class="pill ${sv.online ? "pill-online" : "pill-offline"}">${sv.online ? "Online" : "Offline"}</span></td>
        <td><strong>${escapeHTML(sv.name)}</strong><div class="muted mono">${escapeHTML(sv.code)}</div></td>
        <td>${escapeHTML(sv.location || "-")}</td>
        <td class="mono">${escapeHTML(sv.last_ip || "-")} ${sv.rssi ? `(${sv.rssi} dBm)` : ""}</td>
        <td>
          <span class="mono">${escapeHTML(sv.secret)}</span>
          <button class="btn btn-sm btn-icon" style="margin-left:6px" title="Copy Secret" onclick="copyVal('${escapeAttr(sv.secret)}', 'sub-vendo secret')">${icon("copy-fill", "icon-sm")}</button>
        </td>
        <td><button class="btn btn-sm btn-icon btn-danger" onclick="delVendo(${sv.id})">${icon("trash-fill", "icon-sm")}</button></td>
      </tr>`).join("");
  }

  $("vendo-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    try {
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
      showToast("Sub-vendo added");
      loadVendos();
    } catch (err) {
      showToast(err.message, "error");
    }
  });

  window.delVendo = (id) => confirmDialog({
    title: "Delete Sub-Vendo?",
    message: "Remove this sub-vendo registration?",
    confirmLabel: "Delete",
    danger: true,
    onConfirm: async () => {
      await api("/api/admin/subvendos/" + id, { method: "DELETE" });
      showToast("Sub-vendo deleted");
      loadVendos();
    }
  });

  window.copyVal = (txt, label) => copyText(txt, label);

  // --- Sales Log ---
  async function loadSales() {
    const data = await api("/api/admin/transactions");
    $("sales-tbody").innerHTML = (data.transactions || []).map((t) => `
      <tr>
        <td class="muted mono">${new Date(t.created_at).toLocaleString()}</td>
        <td><strong>${escapeHTML(t.user_name || "#" + t.user_id)}</strong></td>
        <td><span class="pill pill-idle">${escapeHTML(t.type)}</span></td>
        <td class="mono">${escapeHTML(t.subvendo_code || "-")}</td>
        <td class="mono">₱${t.amount_php}</td>
        <td class="mono">${fmtSec(t.seconds_delta)}</td>
        <td>${escapeHTML(t.note)}</td>
      </tr>`).join("");
  }

  // --- QoS & Optimization ---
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
      showToast("QoS rules applied live");
    } catch (err) {
      msg.textContent = err.message;
      msg.className = "err";
      showToast(err.message, "error");
    }
  });

  // --- Settings ---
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
    try {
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
      showToast("Settings saved");
    } catch (err) {
      showToast(err.message, "error");
    }
  });

  // --- System & Manual Update ---
  let updState = { backupId: "", stageId: "" };

  function syncApplyButton() {
    $("btn-update-apply").disabled = !(updState.backupId && $("backup-confirmed").checked && updState.stageId);
  }

  async function loadSystem() {
    const st = await api("/api/admin/system/status");
    const cards = [
      ["Current Version", "v" + st.version, "shield-check-fill", "tile-accent"],
      ["Architecture", st.arch, "broadcast-fill", "tile-violet"],
      ["Signing Key", st.pubkey_configured ? st.pubkey_fingerprint : "Not Configured", "lock-key-fill", st.pubkey_configured ? "tile-success" : "tile-danger"],
      ["Update Mode", st.dev_mode ? "Manual (Dev)" : "Manual Only", "upload-simple-fill", "tile-warning"]
    ];
    $("sys-info").innerHTML = cards.map(([k, v, ic, tile]) => `
      <div class="stat-box">
        <div><div class="k">${k}</div><div class="v" style="font-size:1.05rem">${escapeHTML(v)}</div></div>
        <div class="kpi-tile ${tile}">${icon(ic)}</div>
      </div>`).join("");

    const warn = $("sys-rollback-warn");
    if (st.last_rollback_log) {
      warn.textContent = "Previous update failed to start and was automatically rolled back: " + st.last_rollback_log;
      warn.classList.remove("hidden");
    } else {
      warn.classList.add("hidden");
    }
    syncApplyButton();
  }

  $("backup-confirmed").addEventListener("change", syncApplyButton);

  $("btn-backup-prepare").addEventListener("click", async () => {
    const st = $("backup-status");
    st.textContent = "Creating snapshot...";
    st.className = "muted";
    try {
      const data = await api("/api/admin/backup/prepare", { method: "POST" });
      updState.backupId = data.backup_id;
      const a = document.createElement("a");
      a.href = data.download_url;
      a.download = data.filename;
      document.body.appendChild(a);
      a.click();
      a.remove();
      $("backup-confirmed").disabled = false;
      $("backup-confirmed").checked = false;
      st.textContent = `Saved ${data.filename} (${Math.round(data.size_bytes / 1024)} KB)`;
      st.className = "ok-msg";
      showToast("Backup ready and downloaded");
      syncApplyButton();
    } catch (err) {
      st.textContent = err.message;
      st.className = "err";
      showToast(err.message, "error");
    }
  });

  $("btn-update-verify").addEventListener("click", async () => {
    const fileInput = $("update-file");
    const st = $("verify-status");
    const box = $("verify-box");
    if (!fileInput.files || !fileInput.files[0]) {
      st.textContent = "Select a .tar.gz update file first.";
      st.className = "err";
      return;
    }
    st.textContent = "Uploading and verifying signature + self-test...";
    st.className = "muted";
    box.classList.add("hidden");
    updState.stageId = "";
    syncApplyButton();

    try {
      const fd = new FormData();
      fd.append("file", fileInput.files[0]);
      const res = await fetch("/api/admin/update/stage", { method: "POST", body: fd });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || "Verification failed");

      updState.stageId = data.stage_id;
      const m = data.manifest || {};
      const c = data.checks || {};
      box.innerHTML = `
        <div><strong>Target Version:</strong> <span class="mono">v${escapeHTML(m.version)} (${escapeHTML(m.arch)})</span></div>
        ${m.notes ? `<div><strong>Notes:</strong> ${escapeHTML(m.notes)}</div>` : ""}
        <div class="ok-msg">${icon("check-circle-fill", "icon-sm")} Ed25519 Signature: ${c.signature_ok ? "Verified" : "Failed"}</div>
        <div class="ok-msg">${icon("check-circle-fill", "icon-sm")} Architecture &amp; SHA-256: ${c.arch_ok && c.sha256_ok ? "Verified" : "Failed"}</div>
        <div class="ok-msg">${icon("check-circle-fill", "icon-sm")} Live DB Pre-Flight Self-Test: ${escapeHTML(data.self_test_output || "PASS")}</div>
      `;
      box.classList.remove("hidden");
      st.textContent = "Package verified and staged safely.";
      st.className = "ok-msg";
      showToast("Update package verified");
      syncApplyButton();
    } catch (err) {
      st.textContent = err.message;
      st.className = "err";
      showToast(err.message, "error");
    }
  });

  $("btn-update-apply").addEventListener("click", async () => {
    const st = $("apply-status");
    st.textContent = "Applying update...";
    st.className = "muted";
    $("btn-update-apply").disabled = true;
    try {
      const res = await api("/api/admin/update/apply", {
        method: "POST",
        body: JSON.stringify({
          stage_id: updState.stageId,
          backup_id: updState.backupId,
          confirmed_saved: $("backup-confirmed").checked
        })
      });
      if (res.restarting) {
        st.textContent = `Swapped to v${res.to_version}. Restarting service...`;
        st.className = "ok-msg";
        const poll = setInterval(async () => {
          try {
            const check = await fetch("/api/admin/system/status");
            if (check.ok) {
              clearInterval(poll);
              location.reload();
            }
          } catch {}
        }, 1500);
      } else {
        st.textContent = `Dev mode atomic swap to v${res.to_version} complete!`;
        st.className = "ok-msg";
        showToast(`Updated to v${res.to_version}`);
        updState.stageId = "";
        syncApplyButton();
      }
    } catch (err) {
      st.textContent = err.message;
      st.className = "err";
      showToast(err.message, "error");
      syncApplyButton();
    }
  });

  $("btn-backup-restore").addEventListener("click", () => {
    const fileInput = $("restore-file");
    const st = $("restore-status");
    if (!fileInput.files || !fileInput.files[0]) {
      st.textContent = "Select a backup .tar.gz file first.";
      st.className = "err";
      return;
    }
    confirmDialog({
      title: "Restore from Backup?",
      message: "This will verify SQLite integrity and replace the current database, config.yaml, and custom portal files.",
      confirmLabel: "Restore Backup",
      danger: true,
      onConfirm: async () => {
        st.textContent = "Verifying SQLite integrity and restoring...";
        st.className = "muted";
        const fd = new FormData();
        fd.append("file", fileInput.files[0]);
        const res = await fetch("/api/admin/backup/restore", { method: "POST", body: fd });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(data.error || "Restore failed");
        st.textContent = data.restarting ? "Restored! Service restarting..." : "Backup restored!";
        st.className = "ok-msg";
        showToast("Backup restored");
      }
    });
  });

  // --- Admin Web Terminal (xterm.js + PTY WebSocket) ---
  let term = null;
  let fitAddon = null;
  let termWS = null;
  const dec = new TextDecoder();

  function setTermStatus(online) {
    const el = $("term-status");
    if (!el) return;
    el.textContent = online ? "Connected" : "Disconnected";
    el.className = "pill " + (online ? "pill-online" : "pill-offline");
  }

  function initTerminal() {
    if (term || typeof Terminal === "undefined") return;
    term = new Terminal({
      cursorBlink: true,
      fontFamily: '"SF Mono", ui-monospace, Menlo, Consolas, monospace',
      fontSize: 13,
      theme: {
        background: "#0c0e11",
        foreground: "#f4f4f5",
        cursor: "#10b981",
        selectionBackground: "rgba(16, 185, 129, 0.28)"
      }
    });
    if (typeof FitAddon !== "undefined" && FitAddon.FitAddon) {
      fitAddon = new FitAddon.FitAddon();
      term.loadAddon(fitAddon);
    }
    term.open($("terminal-box"));
    if (fitAddon) fitAddon.fit();

    term.onData((data) => {
      if (termWS && termWS.readyState === WebSocket.OPEN) {
        termWS.send(JSON.stringify({ type: "input", data }));
      }
    });

    window.addEventListener("resize", () => {
      if (currentTab !== "terminal" || !fitAddon || !term) return;
      fitAddon.fit();
      if (termWS && termWS.readyState === WebSocket.OPEN) {
        termWS.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
      }
    });
  }

  function connectTerminal() {
    initTerminal();
    if (!term) {
      showToast("Terminal library failed to load", "error");
      return;
    }
    if (termWS) {
      try { termWS.close(); } catch {}
      termWS = null;
    }
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    termWS = new WebSocket(`${proto}//${location.host}/api/admin/terminal/ws`);
    termWS.binaryType = "arraybuffer";

    termWS.onopen = () => {
      setTermStatus(true);
      if (fitAddon) fitAddon.fit();
      termWS.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
      term.focus();
    };
    termWS.onmessage = (ev) => {
      if (ev.data instanceof ArrayBuffer) {
        term.write(dec.decode(ev.data, { stream: true }));
      } else {
        term.write(ev.data);
      }
    };
    termWS.onclose = () => {
      setTermStatus(false);
    };
    termWS.onerror = () => {
      setTermStatus(false);
    };
  }

  function openTerminalTab() {
    initTerminal();
    if (fitAddon) setTimeout(() => fitAddon.fit(), 30);
    if (!termWS || termWS.readyState !== WebSocket.OPEN) {
      connectTerminal();
    } else if (term) {
      term.focus();
    }
  }

  $("btn-term-reconnect").addEventListener("click", connectTerminal);
  $("btn-term-clear").addEventListener("click", () => { if (term) term.clear(); });
  $("term-quick-cmds").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-cmd]");
    if (!btn) return;
    if (termWS && termWS.readyState === WebSocket.OPEN) {
      termWS.send(JSON.stringify({ type: "input", data: btn.dataset.cmd }));
      if (term) term.focus();
    } else {
      showToast("Terminal not connected", "info");
    }
  });

  // Boot check
  api("/api/admin/overview").then(() => showApp()).catch(() => showLogin());
})();
