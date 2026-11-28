(function () {
  const $ = (id) => document.getElementById(id);
  let currentTab = "overview";
  let userFilter = "all";
  let voucherFilter = "all";
  let voucherDetailFilter = "all";
  let activeVoucherBatchID = null;
  let activeVoucherBatch = null;
  let cachedVoucherBatches = [];
  let userLogEvent = "all";
  let userLogUserID = 0;
  let userLogUserName = "";
  let salesView = "cards";
  let salesKind = "";
  let salesFilterLabel = "";
  let salesTxFilter = { subvendo: "", partner: "", type: "" };
  let cachedUsers = [];
  let cachedVouchers = [];
  let cachedVendos = [];
  let cachedPartners = [];
  let cachedRates = [];
  let cachedSalesCards = [];
  let cachedSalesTx = [];

  const { icon, escapeHTML, escapeAttr, Toast, Menu, Modal, Select, Button } = window.PisoUI;
  const showToast = Toast.show;
  const openModal = Modal.open;
  const closeModal = Modal.close;
  const confirmDialog = Modal.confirm;
  const closeRowMenu = Menu.close;

  function copyText(text, label, btn) {
    const ok = () => {
      showToast(`Copied ${label}`);
      if (btn) Button.flashSuccess(btn, "Copied", 1000);
    };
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

  function fmtBytes(bytes) {
    const n = Math.max(0, Number(bytes) || 0);
    if (n < 1024) return `${n} B`;
    const units = ["KB", "MB", "GB", "TB"];
    let val = n / 1024;
    let idx = 0;
    while (val >= 1024 && idx < units.length - 1) {
      val /= 1024;
      idx++;
    }
    return `${val.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
  }

  function fmtUptime(sec) {
    sec = Math.max(0, Math.floor(Number(sec) || 0));
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = sec % 60;
    if (d > 0) return `${d}d ${h}h ${m}m`;
    if (h > 0) return `${h}h ${m}m`;
    return `${m}m ${s}s`;
  }

  function severityColor(pct) {
    if (pct >= 90) return "var(--danger)";
    if (pct >= 75) return "var(--warning)";
    return "var(--accent)";
  }

  function renderSparklineSVG(values, color, gradId) {
    const pts = (!values || values.length === 0)
      ? [0, 0]
      : (values.length === 1 ? [values[0], values[0]] : values);
    const w = 240;
    const h = 68;
    const padT = 6;
    const padB = 4;
    const innerH = h - padT - padB;
    const coords = pts.map((raw, i) => {
      const v = Math.min(100, Math.max(0, Number(raw) || 0));
      const x = (i / (pts.length - 1)) * w;
      const y = padT + innerH - (v / 100) * innerH;
      return [Number(x.toFixed(1)), Number(y.toFixed(1))];
    });
    const linePts = coords.map(([x, y]) => `${x},${y}`).join(" ");
    const areaD = `M 0,${h - padB} L ` + coords.map(([x, y]) => `${x},${y}`).join(" L ") + ` L ${w},${h - padB} Z`;
    const [lastX, lastY] = coords[coords.length - 1];
    const midY = (padT + innerH * 0.5).toFixed(1);
    const dotTopPct = ((lastY / h) * 100).toFixed(2);
    return `
      <div class="spark-wrap">
        <svg class="spark-svg" viewBox="0 0 ${w} ${h}" preserveAspectRatio="none" aria-hidden="true">
          <defs>
            <linearGradient id="${gradId}" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stop-color="${color}" stop-opacity="0.28"/>
              <stop offset="100%" stop-color="${color}" stop-opacity="0.02"/>
            </linearGradient>
          </defs>
          <line x1="0" y1="${padT}" x2="${w}" y2="${padT}" stroke="var(--border)" stroke-dasharray="3 3" stroke-width="1"/>
          <line x1="0" y1="${midY}" x2="${w}" y2="${midY}" stroke="var(--border)" stroke-dasharray="3 3" stroke-width="1"/>
          <path d="${areaD}" fill="url(#${gradId})"/>
          <polyline fill="none" stroke="${color}" stroke-width="1.8" vector-effect="non-scaling-stroke" stroke-linejoin="round" stroke-linecap="round" points="${linePts}"/>
        </svg>
        <span class="spark-dot" style="left:100%;top:${dotTopPct}%;background:${color}"></span>
      </div>`;
  }

  function renderDiskDonutSVG(pct, color) {
    const r = 28;
    const circ = 2 * Math.PI * r;
    const clamped = Math.min(100, Math.max(0, Number(pct) || 0));
    const offset = circ * (1 - clamped / 100);
    return `
      <svg class="donut-svg" viewBox="0 0 72 72" aria-hidden="true">
        <circle cx="36" cy="36" r="${r}" fill="none" stroke="var(--bg)" stroke-width="7"/>
        <circle cx="36" cy="36" r="${r}" fill="none" stroke="${color}" stroke-width="7"
          stroke-dasharray="${circ.toFixed(2)}" stroke-dashoffset="${offset.toFixed(2)}"
          stroke-linecap="round" transform="rotate(-90 36 36)"/>
        <text x="36" y="39" text-anchor="middle" fill="var(--text)"
          font-family="var(--font-mono)" font-size="13" font-weight="700">${clamped.toFixed(0)}%</text>
      </svg>`;
  }

  function renderLoadBarsSVG(l1, l5, l15, cores) {
    const c = Math.max(1, Number(cores) || 1);
    const vals = [
      { label: "1m", val: Math.max(0, Number(l1) || 0) },
      { label: "5m", val: Math.max(0, Number(l5) || 0) },
      { label: "15m", val: Math.max(0, Number(l15) || 0) }
    ];
    const maxY = Math.max(c * 1.25, vals[0].val, vals[1].val, vals[2].val, 1);
    const w = 240;
    const h = 72;
    const topPad = 14;
    const botPad = 16;
    const plotH = h - topPad - botPad;
    const ceilY = (topPad + plotH - (c / maxY) * plotH).toFixed(1);
    const barW = 36;
    const xs = [32, 102, 172];
    const barsHTML = vals.map((item, i) => {
      const ratio = item.val / maxY;
      const bh = Math.max(3, ratio * plotH);
      const bx = xs[i];
      const by = topPad + plotH - bh;
      const col = severityColor((item.val / c) * 100);
      return `
        <rect x="${bx}" y="${by.toFixed(1)}" width="${barW}" height="${bh.toFixed(1)}" rx="3" fill="${col}"/>
        <text x="${bx + barW / 2}" y="${Math.max(10, by - 3).toFixed(1)}" text-anchor="middle"
          fill="var(--text)" font-family="var(--font-mono)" font-size="9.5" font-weight="600">${item.val.toFixed(2)}</text>
        <text x="${bx + barW / 2}" y="${h - 3}" text-anchor="middle"
          fill="var(--muted)" font-family="var(--font-mono)" font-size="9.5">${item.label}</text>`;
    }).join("");

    return `
      <svg class="load-bars-svg" viewBox="0 0 ${w} ${h}" aria-hidden="true">
        <line x1="8" y1="${ceilY}" x2="${w - 8}" y2="${ceilY}" stroke="var(--warning)" stroke-opacity="0.55" stroke-dasharray="3 3" stroke-width="1"/>
        <text x="${w - 8}" y="${Math.max(10, Number(ceilY) - 3).toFixed(1)}" text-anchor="end"
          fill="var(--warning)" font-family="var(--font-mono)" font-size="8.5">${c}c cap</text>
        ${barsHTML}
      </svg>`;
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

  function switchTab(tab) {
    const btn = document.querySelector(`#nav button[data-tab="${tab}"]`);
    if (!btn) return;
    currentTab = tab;
    $("topbar-title").textContent = btn.dataset.title || btn.textContent.trim();
    if (btn.dataset.icon && $("mobile-menu-icon-use")) {
      $("mobile-menu-icon-use").setAttribute("href", "/admin/icons.svg?v=3#ph-" + btn.dataset.icon);
    }
    document.querySelectorAll("#nav button").forEach((b) => b.classList.toggle("active", b === btn));
    document.querySelectorAll(".tab").forEach((t) => t.classList.toggle("hidden", t.id !== "tab-" + currentTab));
    closeMobileMenu();
    loadTab(currentTab);
  }

  $("nav").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-tab]");
    if (!btn) return;
    switchTab(btn.dataset.tab);
  });

  $("btn-refresh-tab").addEventListener("click", async () => {
    try {
      await loadTab(currentTab);
      Button.flashSuccess($("btn-refresh-tab"), "Updated", 1000);
    } catch {}
  });

  async function loadSidebarMeta() {
    try {
      const st = await api("/api/admin/system/status");
      $("sb-version").textContent = "v" + st.version + (st.dev_mode ? " • dev" : "");
    } catch {}
  }

  async function loadTab(tab) {
    if (tab === "overview") return loadOverview();
    if (tab === "users") return loadUsers();
    if (tab === "user-logs") return loadUserLogs();
    if (tab === "rates") return loadRates();
    if (tab === "vouchers") return loadVouchers();
    if (tab === "subvendos") return loadVendos();
    if (tab === "portal") return loadPortalConfig();
    if (tab === "sales") return loadSales();
    if (tab === "qos") return loadQoS();
    if (tab === "settings") return loadSettings();
    if (tab === "system") return loadSystem();
    if (tab === "terminal") return openTerminalTab();
  }

  let overviewInFlight = false;

  async function loadOverview() {
    if (overviewInFlight) return;
    overviewInFlight = true;
    try {
      const data = await api("/api/admin/overview");
      const s = data.stats;
      const n = data.network || {};
      const sys = data.system || {};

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

      $("sys-host-meta").textContent = `${sys.hostname || "host"} • ${sys.os || ""}/${sys.arch || ""} • ${sys.cpu_cores || 0} cores`;
      const hist = Array.isArray(sys.history) ? sys.history : [];
      const cpuPct = typeof sys.cpu_percent === "number" && sys.cpu_percent >= 0 ? sys.cpu_percent : null;
      const memPct = Math.min(100, Math.max(0, Number(sys.mem_percent) || 0));
      const diskPct = Math.min(100, Math.max(0, Number(sys.disk_percent) || 0));
      const diskUsed = Number(sys.disk_used_bytes) || 0;
      const diskTotal = Number(sys.disk_total_bytes) || 0;
      const diskFree = Math.max(0, diskTotal - diskUsed);
      const cores = Math.max(1, Number(sys.cpu_cores) || 1);
      const l1 = Number(sys.load_1) || 0;
      const l5 = Number(sys.load_5) || 0;
      const l15 = Number(sys.load_15) || 0;
      const loadRatio = l1 / cores;
      const loadBadge = loadRatio >= 1.0
        ? `<span class="chart-badge badge-danger">Overloaded</span>`
        : (loadRatio >= 0.7 ? `<span class="chart-badge badge-warn">Busy</span>` : `<span class="chart-badge badge-ok">Healthy</span>`);
      const windowSec = hist.length > 1 ? Math.max(5, hist[hist.length - 1].ts - hist[0].ts) : 0;
      const windowLabel = windowSec >= 60 ? `Last ${Math.round(windowSec / 60)}m` : (windowSec > 0 ? `Last ${windowSec}s` : "Live");

      const cpuSeries = hist.map((p) => (typeof p.cpu === "number" && p.cpu >= 0 ? p.cpu : 0));
      const memSeries = hist.map((p) => Number(p.mem) || 0);
      const cpuCol = cpuPct !== null ? severityColor(cpuPct) : "var(--accent)";
      const memCol = severityColor(memPct);
      const diskCol = severityColor(diskPct);

      $("sys-charts").innerHTML = `
        <div class="chart-card">
          <div class="chart-head">
            <div><div class="k">CPU Usage</div><div class="chart-sub">${cores} cores • ${windowLabel}</div></div>
            <div class="val" style="color:${cpuCol}">${cpuPct !== null ? `${cpuPct.toFixed(1)}%` : "N/A"}</div>
          </div>
          ${renderSparklineSVG(cpuSeries, cpuCol, "grad-cpu")}
        </div>
        <div class="chart-card">
          <div class="chart-head">
            <div><div class="k">Memory Usage</div><div class="chart-sub">${escapeHTML(fmtBytes(sys.mem_used_bytes))} / ${escapeHTML(fmtBytes(sys.mem_total_bytes))}</div></div>
            <div class="val" style="color:${memCol}">${memPct.toFixed(0)}%</div>
          </div>
          ${renderSparklineSVG(memSeries, memCol, "grad-mem")}
        </div>
        <div class="chart-card">
          <div class="chart-head">
            <div><div class="k">Disk Storage</div><div class="chart-sub">Database filesystem</div></div>
            <div class="val" style="color:${diskCol}">${diskPct.toFixed(0)}%</div>
          </div>
          <div class="donut-wrap">
            ${renderDiskDonutSVG(diskPct, diskCol)}
            <div class="donut-legend">
              <div class="donut-legend-row"><span>Used</span><strong>${escapeHTML(fmtBytes(diskUsed))}</strong></div>
              <div class="donut-legend-row"><span>Free</span><strong>${escapeHTML(fmtBytes(diskFree))}</strong></div>
              <div class="donut-legend-row"><span>Total</span><strong>${escapeHTML(fmtBytes(diskTotal))}</strong></div>
            </div>
          </div>
        </div>
        <div class="chart-card">
          <div class="chart-head">
            <div><div class="k">Load Average</div><div class="chart-sub">1m / 5m / 15m vs ${cores}c</div></div>
            ${loadBadge}
          </div>
          ${renderLoadBarsSVG(l1, l5, l15, cores)}
        </div>`;

      const tempText = typeof sys.temp_c === "number" && sys.temp_c >= 0 ? `${sys.temp_c.toFixed(1)} °C` : "N/A";
      const tempColor = typeof sys.temp_c === "number" && sys.temp_c >= 85
        ? "var(--danger)"
        : (typeof sys.temp_c === "number" && sys.temp_c >= 75 ? "var(--warning)" : "");
      const metaItems = [
        ["System Uptime", fmtUptime(sys.uptime_sec), ""],
        ["CPU Temperature", tempText, tempColor],
        ["Service Uptime", fmtUptime(sys.app_uptime_sec), ""],
        ["Go Runtime", `${sys.goroutines || 0} goroutines • ${fmtBytes(sys.app_mem_bytes)}`, ""]
      ];
      $("sys-meta-grid").innerHTML = metaItems.map(([k, v, col]) => `
        <div class="sys-meta-cell">
          <div class="k">${k}</div>
          <div class="v" title="${escapeHTML(v)}"${col ? ` style="color:${col}"` : ""}>${escapeHTML(v)}</div>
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
    } finally {
      overviewInFlight = false;
    }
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
                <div class="muted">${u.public_id ? `<span class="mono">${escapeHTML(u.public_id)}</span> • ` : ""}${escapeHTML(u.device_model || u.dhcp_hostname || "-")}</div>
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
    const u = cachedUsers.find((x) => x.id === id);
    if (!u) return;
    const isActive = u.status === "active";
    const isBanned = u.status === "banned";
    const safeName = escapeAttr(u.display_name);

    Menu.open(ev.currentTarget, [
      { icon: "pencil-simple-fill", label: "Edit User", onClick: () => editUserModal(u.id) },
      { icon: "clock-countdown-fill", label: "Adjust Time", onClick: () => adjustTimeModal(u.id, safeName) },
      { icon: isActive ? "pause-fill" : "play-fill", label: isActive ? "Pause Session" : "Resume Session", onClick: () => togglePause(u.id, u.status) },
      { icon: "list-fill", label: "View Logs", onClick: () => viewUserLogs(u.id, u.display_name || "Device #" + u.id) },
      { icon: "git-merge-fill", label: "Merge Profile", onClick: () => mergeUserModal(u.id, safeName) },
      { divider: true },
      { icon: "prohibit-fill", label: isBanned ? "Unban User" : "Ban User", danger: true, onClick: () => toggleBan(u.id, isBanned, safeName) }
    ]);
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
    cachedRates = data.rates || [];
    $("rates-tbody").innerHTML = cachedRates.map((r) => `
      <tr>
        <td class="mono"><strong>₱${r.amount_php}</strong></td>
        <td class="mono">${fmtSec(r.duration_seconds)}</td>
        <td>${escapeHTML(r.label)}</td>
        <td class="mono">${r.up_kbps}/${r.down_kbps} Kbps</td>
        <td class="actions-cell">
          <button class="btn btn-sm btn-icon" title="Edit Rate" onclick="editRateModal(${r.id})">${icon("pencil-simple-fill", "icon-sm")}</button>
          <button class="btn btn-sm btn-icon btn-danger" onclick="delRate(${r.id})">${icon("trash-fill", "icon-sm")}</button>
        </td>
      </tr>`).join("");
  }

  window.editRateModal = (id) => {
    const r = cachedRates.find((x) => x.id === id);
    if (!r) return;
    openModal({
      title: `Edit ₱${r.amount_php} Rate`,
      iconName: "pencil-simple-fill",
      bodyHTML: `
        <div class="form-row">
          <label class="field-label" style="flex:1">Amount (₱)<input id="m-rate-php" type="number" min="1" value="${r.amount_php}" required></label>
          <label class="field-label" style="flex:1">Minutes<input id="m-rate-mins" type="number" min="1" value="${Math.round(r.duration_seconds / 60)}" required></label>
        </div>
        <label class="field-label">Label<input id="m-rate-label" type="text" value="${escapeHTML(r.label)}"></label>
        <div class="form-row">
          <label class="field-label" style="flex:1">Up (Kbps)<input id="m-rate-up" type="number" min="0" value="${r.up_kbps || 0}"></label>
          <label class="field-label" style="flex:1">Down (Kbps)<input id="m-rate-down" type="number" min="0" value="${r.down_kbps || 0}"></label>
        </div>
        <label class="toggle-row"><span>Allow Pause Time</span><input id="m-rate-pause" type="checkbox" ${r.allow_pause ? "checked" : ""}></label>
      `,
      onSubmit: async () => {
        const upVal = parseInt($("m-rate-up").value, 10);
        const downVal = parseInt($("m-rate-down").value, 10);
        await api("/api/admin/rates", {
          method: "POST",
          body: JSON.stringify({
            id: r.id,
            amount_php: parseInt($("m-rate-php").value, 10),
            duration_seconds: parseInt($("m-rate-mins").value, 10) * 60,
            label: $("m-rate-label").value.trim(),
            up_kbps: Number.isFinite(upVal) && upVal >= 0 ? upVal : 0,
            down_kbps: Number.isFinite(downVal) && downVal >= 0 ? downVal : 0,
            allow_pause: $("m-rate-pause").checked
          })
        });
        showToast("Rate updated");
        loadRates();
      }
    });
  };

  $("rate-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    try {
      const upVal = parseInt($("rate-up").value, 10);
      const downVal = parseInt($("rate-down").value, 10);
      await api("/api/admin/rates", {
        method: "POST",
        body: JSON.stringify({
          amount_php: parseInt($("rate-php").value, 10),
          duration_seconds: parseInt($("rate-mins").value, 10) * 60,
          label: $("rate-label").value.trim(),
          up_kbps: Number.isFinite(upVal) && upVal >= 0 ? upVal : 5000,
          down_kbps: Number.isFinite(downVal) && downVal >= 0 ? downVal : 15000,
          allow_pause: true
        })
      });
      e.target.reset();
      $("rate-up").value = 5000;
      $("rate-down").value = 15000;
      Button.flashSuccess($("rate-form").querySelector('button[type="submit"]'), "Saved", 1000);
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

  // --- Partners ---
  function populatePartnerSelects() {
    const assignOpts = `<option value="">Owner / Direct</option>` + cachedPartners.map((p) =>
      `<option value="${p.id}">${escapeHTML(p.name)}${p.share_pct ? ` (${p.share_pct}%)` : ""}</option>`
    ).join("");
    const filterOpts = `<option value="">All Partners</option><option value="owner">Owner / Direct</option>` + cachedPartners.map((p) =>
      `<option value="${p.id}">${escapeHTML(p.name)}</option>`
    ).join("");

    [$("v-partner")].forEach((sel) => {
      if (!sel) return;
      const cur = sel.value;
      sel.innerHTML = assignOpts;
      if ([...sel.options].some((o) => o.value === cur)) sel.value = cur;
      Select.sync(sel);
    });
    [$("v-filter-partner")].forEach((sel) => {
      if (!sel) return;
      const cur = sel.value;
      sel.innerHTML = filterOpts;
      if ([...sel.options].some((o) => o.value === cur)) sel.value = cur;
      Select.sync(sel);
    });
  }

  async function loadPartners() {
    const data = await api("/api/admin/partners");
    cachedPartners = data.partners || [];
    populatePartnerSelects();
  }

  function openPartnersModal() {
    const bd = $("modal-backdrop");
    const render = () => {
      const rows = cachedPartners.map((p) => `
        <tr>
          <td><strong>${escapeHTML(p.name)}</strong>${p.notes ? `<div class="muted">${escapeHTML(p.notes)}</div>` : ""}</td>
          <td class="mono">${p.share_pct || 0}%</td>
          <td class="actions-cell"><button type="button" class="btn btn-sm btn-icon btn-danger" data-del-partner="${p.id}">${icon("trash-fill", "icon-sm")}</button></td>
        </tr>`).join("") || `<tr><td colspan="3" class="muted" style="text-align:center;padding:12px">No partners added yet.</td></tr>`;

      bd.innerHTML = `
        <div class="modal-card" style="max-width:520px" role="dialog" aria-modal="true">
          <div class="modal-head">
            <div class="modal-title">${icon("users-three-fill")} <span>Manage Partners</span></div>
          </div>
          <p class="muted">Assign vouchers or sub-vendos to partners to track daily sales &amp; commission splits.</p>
          <form id="pm-add-form" class="form-row">
            <label class="field-label" style="flex:2;min-width:140px">Partner Name<input id="pm-name" type="text" placeholder="Ate Ana Store" required></label>
            <label class="field-label" style="width:90px">Share %<input id="pm-share" type="number" min="0" max="100" value="0"></label>
            <label class="field-label" style="flex:1;min-width:110px">Notes<input id="pm-notes" type="text" placeholder="Optional"></label>
            <button type="submit" class="btn btn-primary">${icon("plus-circle-fill", "icon-sm")} Add</button>
          </form>
          <div class="table-wrap" style="border:1px solid var(--border);border-radius:var(--radius-sm);max-height:240px;overflow:auto">
            <table>
              <thead><tr><th>Partner</th><th>Share</th><th></th></tr></thead>
              <tbody>${rows}</tbody>
            </table>
          </div>
          <div class="modal-foot">
            <button type="button" id="pm-done" class="btn">Close</button>
          </div>
        </div>`;
      bd.classList.remove("hidden");
      window.PisoUI.enhanceAll(bd);
      $("pm-done").onclick = closeModal;
      bd.onclick = (e) => { if (e.target === bd) closeModal(); };

      $("pm-add-form").onsubmit = async (e) => {
        e.preventDefault();
        try {
          await api("/api/admin/partners", {
            method: "POST",
            body: JSON.stringify({
              name: $("pm-name").value.trim(),
              share_pct: parseInt($("pm-share").value, 10) || 0,
              notes: $("pm-notes").value.trim()
            })
          });
          await loadPartners();
          showToast("Partner added");
          render();
          if (currentTab === "vouchers") loadVouchers();
          if (currentTab === "subvendos") loadVendos();
          if (currentTab === "sales") loadSales();
        } catch (err) {
          showToast(err.message, "error");
        }
      };

      bd.querySelectorAll("button[data-del-partner]").forEach((b) => {
        b.onclick = async () => {
          try {
            await api("/api/admin/partners/" + b.dataset.delPartner, { method: "DELETE" });
            await loadPartners();
            showToast("Partner removed");
            render();
            if (currentTab === "vouchers") loadVouchers();
            if (currentTab === "subvendos") loadVendos();
            if (currentTab === "sales") loadSales();
          } catch (err) {
            showToast(err.message, "error");
          }
        };
      });
    };
    loadPartners().then(render).catch((err) => showToast(err.message, "error"));
  }

  $("btn-manage-partners-v").addEventListener("click", openPartnersModal);
  $("btn-manage-partners-s").addEventListener("click", openPartnersModal);

  // --- Vouchers (Files & Detail View) ---
  const VoucherExport = window.PisoVoucherExport;

  let cachedPortalTitle = "Piso WiFi";

  function portalTitleForExport() {
    return ($("pc-title") && $("pc-title").value.trim()) || cachedPortalTitle || "Piso WiFi";
  }

  $("voucher-filters").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-vfilter]");
    if (!btn) return;
    voucherFilter = btn.dataset.vfilter;
    document.querySelectorAll("#voucher-filters .filter-pill").forEach((b) => b.classList.toggle("active", b === btn));
    renderVoucherBatchesTable();
  });
  $("v-filter-partner").addEventListener("change", renderVoucherBatchesTable);

  $("vbatch-status-filters").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-vdfilter]");
    if (!btn) return;
    voucherDetailFilter = btn.dataset.vdfilter;
    document.querySelectorAll("#vbatch-status-filters .filter-pill").forEach((b) => b.classList.toggle("active", b === btn));
    renderVoucherDetailTable();
  });

  $("btn-vbatch-back").addEventListener("click", () => {
    activeVoucherBatchID = null;
    activeVoucherBatch = null;
    loadVouchers();
  });

  $("btn-vbatch-csv").addEventListener("click", () => {
    if (!activeVoucherBatch) return;
    VoucherExport.toCSV(activeVoucherBatch, cachedVouchers);
    Button.flashSuccess($("btn-vbatch-csv"), "Exported", 1000);
  });
  $("btn-vbatch-pdf").addEventListener("click", () => {
    if (!activeVoucherBatch) return;
    VoucherExport.toPDF(activeVoucherBatch, cachedVouchers, portalTitleForExport());
    Button.flashSuccess($("btn-vbatch-pdf"), "Exported", 1000);
  });

  $("v-mins").addEventListener("input", () => {
    const mins = parseInt($("v-mins").value, 10) || 0;
    const match = cachedRates.find((r) => Math.round(r.duration_seconds / 60) === mins);
    if (match) $("v-price").value = match.amount_php;
  });

  async function loadVouchers() {
    $("voucher-files-view").classList.toggle("hidden", activeVoucherBatchID !== null);
    $("voucher-detail-view").classList.toggle("hidden", activeVoucherBatchID === null);

    if (activeVoucherBatchID !== null) {
      const [bRes] = await Promise.all([
        api("/api/admin/voucher-batches/" + activeVoucherBatchID),
        loadPartners()
      ]);
      activeVoucherBatch = bRes.batch;
      cachedVouchers = bRes.vouchers || [];
      $("vbatch-title").textContent = activeVoucherBatch.name;
      $("vbatch-meta").textContent = `${activeVoucherBatch.partner_name || "Owner / Direct"} • ${fmtSec(activeVoucherBatch.duration_seconds)} • ${activeVoucherBatch.amount_php > 0 ? "₱" + activeVoucherBatch.amount_php : "Free"} • ${activeVoucherBatch.unused_count}/${activeVoucherBatch.total_count} unused`;
      renderVoucherDetailTable();
      return;
    }

    const [bRes, rRes] = await Promise.all([
      api("/api/admin/voucher-batches"),
      api("/api/admin/rates").catch(() => ({ rates: [] })),
      loadPartners()
    ]);
    cachedVoucherBatches = bRes.batches || [];
    cachedRates = rRes.rates || [];
    renderVoucherBatchesTable();
  }

  function renderVoucherBatchesTable() {
    const pf = $("v-filter-partner").value;
    const list = cachedVoucherBatches.filter((b) => {
      if (voucherFilter === "unused" && b.unused_count <= 0) return false;
      if (voucherFilter === "redeemed" && b.unused_count > 0) return false;
      if (pf === "owner" && b.partner_id) return false;
      if (pf && pf !== "owner" && String(b.partner_id || "") !== pf) return false;
      return true;
    });
    $("voucher-batches-tbody").innerHTML = list.map((b) => {
      const pill = b.unused_count > 0
        ? `<span class="pill pill-active">${b.unused_count} / ${b.total_count} unused</span>`
        : `<span class="pill pill-idle">0 / ${b.total_count} unused</span>`;
      return `
        <tr class="row-clickable" data-open-batch="${b.id}">
          <td>
            <div style="display:flex;align-items:center;gap:8px">
              <span style="color:var(--accent)">${icon("ticket-fill", "icon-sm")}</span>
              <div>
                <div class="mono"><strong>${escapeHTML(b.name)}</strong></div>
                ${b.prefix ? `<div class="muted mono">${escapeHTML(b.prefix)}</div>` : ""}
              </div>
            </div>
          </td>
          <td>${escapeHTML(b.partner_name || "Owner / Direct")}</td>
          <td class="mono">${fmtSec(b.duration_seconds)} • ${b.amount_php > 0 ? "₱" + b.amount_php : "Free"}</td>
          <td>${pill}</td>
          <td class="actions-cell" onclick="event.stopPropagation()">
            <button class="btn btn-sm btn-icon" title="Actions" aria-haspopup="menu" onclick="openBatchMenu(event, ${b.id})">${icon("dots-three-fill")}</button>
          </td>
        </tr>`;
    }).join("") || `<tr><td colspan="5" class="muted" style="text-align:center;padding:18px">No voucher files yet</td></tr>`;

    $("voucher-batches-tbody").querySelectorAll("tr[data-open-batch]").forEach((tr) => {
      tr.onclick = () => {
        activeVoucherBatchID = parseInt(tr.dataset.openBatch, 10);
        voucherDetailFilter = "all";
        document.querySelectorAll("#vbatch-status-filters .filter-pill").forEach((p) => p.classList.toggle("active", p.dataset.vdfilter === "all"));
        loadVouchers();
      };
    });
  }

  window.openBatchMenu = (ev, id) => {
    ev.stopPropagation();
    const b = cachedVoucherBatches.find((x) => x.id === id);
    if (!b) return;
    Menu.open(ev.currentTarget, [
      {
        icon: "ticket-fill",
        label: "Open File",
        onClick: () => {
          activeVoucherBatchID = b.id;
          voucherDetailFilter = "all";
          document.querySelectorAll("#vbatch-status-filters .filter-pill").forEach((p) => p.classList.toggle("active", p.dataset.vdfilter === "all"));
          loadVouchers();
        }
      },
      { icon: "download-simple-fill", label: "Export CSV", onClick: () => exportBatchFile(b.id, "csv") },
      { icon: "receipt-fill", label: "Export PDF", onClick: () => exportBatchFile(b.id, "pdf") },
      { divider: true },
      { icon: "trash-fill", label: "Delete File", danger: true, onClick: () => delVoucherBatch(b.id, b.name) }
    ]);
  };

  function renderVoucherDetailTable() {
    const list = cachedVouchers.filter((v) => {
      if (voucherDetailFilter === "unused") return !v.redeemed_at;
      if (voucherDetailFilter === "redeemed") return !!v.redeemed_at;
      return true;
    });
    $("vouchers-tbody").innerHTML = list.map((v) => `
      <tr>
        <td>
          <span class="mono" style="font-weight:700">${escapeHTML(v.code)}</span>
          <button class="btn btn-sm btn-icon" style="margin-left:6px" title="Copy Code" onclick="copyVal(this, '${escapeAttr(v.code)}', 'voucher code')">${icon("copy-fill", "icon-sm")}</button>
        </td>
        <td class="mono">${fmtSec(v.duration_seconds)}</td>
        <td class="mono">${v.amount_php > 0 ? "₱" + v.amount_php : "-"}</td>
        <td>${v.redeemed_at ? `<span class="pill pill-idle">Redeemed${v.redeemed_by_name ? " • " + escapeHTML(v.redeemed_by_name) : ""}</span>` : `<span class="pill pill-active">Unused</span>`}</td>
        <td class="actions-cell"><button class="btn btn-sm btn-icon btn-danger" onclick="delVoucher(${v.id})">${icon("trash-fill", "icon-sm")}</button></td>
      </tr>`).join("") || `<tr><td colspan="5" class="muted" style="text-align:center;padding:18px">No vouchers in this file</td></tr>`;
  }

  window.exportBatchFile = async (id, fmt) => {
    try {
      const data = await api("/api/admin/voucher-batches/" + id);
      if (fmt === "csv") VoucherExport.toCSV(data.batch, data.vouchers);
      else if (fmt === "pdf") VoucherExport.toPDF(data.batch, data.vouchers, portalTitleForExport());
    } catch (err) {
      showToast(err.message, "error");
    }
  };

  window.delVoucherBatch = (id, name) => confirmDialog({
    title: "Delete Voucher File?",
    message: `Delete "${name}" and all vouchers inside it?`,
    confirmLabel: "Delete File",
    danger: true,
    onConfirm: async () => {
      await api("/api/admin/voucher-batches/" + id, { method: "DELETE" });
      if (activeVoucherBatchID === id) {
        activeVoucherBatchID = null;
        activeVoucherBatch = null;
      }
      showToast("Voucher file deleted");
      loadVouchers();
    }
  });

  let lastGeneratedBatch = null;
  let voucherGenTimer = null;

  function setVoucherGenState(state) {
    const slot = $("v-gen-slot");
    if (!slot) return;
    slot.dataset.state = state;
    $("btn-v-generate").tabIndex = state === "generate" ? 0 : -1;
    $("btn-v-gen-csv").tabIndex = state === "export" ? 0 : -1;
    $("btn-v-gen-pdf").tabIndex = state === "export" ? 0 : -1;
  }

  $("btn-v-gen-csv").addEventListener("click", () => {
    if (!lastGeneratedBatch) return;
    VoucherExport.toCSV(lastGeneratedBatch.batch, lastGeneratedBatch.vouchers);
    Button.flashSuccess($("btn-v-gen-csv"), "Done", 1000);
  });
  $("btn-v-gen-pdf").addEventListener("click", () => {
    if (!lastGeneratedBatch) return;
    VoucherExport.toPDF(lastGeneratedBatch.batch, lastGeneratedBatch.vouchers, portalTitleForExport());
    Button.flashSuccess($("btn-v-gen-pdf"), "Done", 1000);
  });

  ["input", "change"].forEach((evName) => {
    $("voucher-gen-form").addEventListener(evName, () => {
      if (voucherGenTimer) {
        clearTimeout(voucherGenTimer);
        voucherGenTimer = null;
      }
      if (lastGeneratedBatch || $("v-gen-slot").dataset.state !== "generate") {
        lastGeneratedBatch = null;
        setVoucherGenState("generate");
      }
    });
  });

  $("voucher-gen-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    try {
      const pid = parseInt($("v-partner").value, 10);
      const res = await api("/api/admin/vouchers", {
        method: "POST",
        body: JSON.stringify({
          count: parseInt($("v-count").value, 10) || 1,
          duration_seconds: parseInt($("v-mins").value, 10) * 60,
          amount_php: parseInt($("v-price").value, 10) || 0,
          partner_id: pid > 0 ? pid : null,
          code_length: parseInt($("v-len").value, 10) || 6,
          prefix: $("v-prefix").value.trim()
        })
      });
      if (voucherGenTimer) clearTimeout(voucherGenTimer);
      lastGeneratedBatch = { batch: res.batch, vouchers: res.vouchers || [] };
      setVoucherGenState("success");
      voucherGenTimer = setTimeout(() => {
        voucherGenTimer = null;
        if (lastGeneratedBatch) setVoucherGenState("export");
      }, 1000);
      showToast("Voucher file generated");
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
    cachedVendos = data.subvendos || [];
    $("vendos-tbody").innerHTML = cachedVendos.map((sv) => `
      <tr>
        <td><span class="pill ${sv.online ? "pill-online" : "pill-offline"}">${sv.online ? "Online" : "Offline"}</span></td>
        <td><strong>${escapeHTML(sv.name)}</strong><div class="muted mono">${escapeHTML(sv.code)}</div></td>
        <td>${escapeHTML(sv.location || "-")}</td>
        <td class="mono">${escapeHTML(sv.last_ip || "-")} ${sv.rssi ? `(${sv.rssi} dBm)` : ""}</td>
        <td>
          <span class="mono">${escapeHTML(sv.secret)}</span>
          <button class="btn btn-sm btn-icon" style="margin-left:6px" title="Copy Secret" onclick="copyVal(this, '${escapeAttr(sv.secret)}', 'sub-vendo secret')">${icon("copy-fill", "icon-sm")}</button>
        </td>
        <td class="actions-cell">
          <button class="btn btn-sm btn-icon" title="Edit Sub-Vendo" onclick="editVendoModal(${sv.id})">${icon("pencil-simple-fill", "icon-sm")}</button>
          <button class="btn btn-sm btn-icon btn-danger" onclick="delVendo(${sv.id})">${icon("trash-fill", "icon-sm")}</button>
        </td>
      </tr>`).join("");
  }

  window.editVendoModal = (id) => {
    const sv = cachedVendos.find((x) => x.id === id);
    if (!sv) return;
    openModal({
      title: `Edit ${sv.name}`,
      iconName: "pencil-simple-fill",
      bodyHTML: `
        <label class="field-label">Name<input id="m-sv-name" type="text" value="${escapeHTML(sv.name)}" required></label>
        <label class="field-label">Code<input id="m-sv-code" type="text" value="${escapeHTML(sv.code)}" required></label>
        <label class="field-label">Location<input id="m-sv-loc" type="text" value="${escapeHTML(sv.location)}"></label>
        <label class="toggle-row"><span>Enabled</span><input id="m-sv-en" type="checkbox" ${sv.enabled ? "checked" : ""}></label>
      `,
      onSubmit: async () => {
        await api("/api/admin/subvendos", {
          method: "POST",
          body: JSON.stringify({
            id: sv.id,
            name: $("m-sv-name").value.trim(),
            code: $("m-sv-code").value.trim(),
            location: $("m-sv-loc").value.trim(),
            enabled: $("m-sv-en").checked
          })
        });
        showToast("Sub-vendo updated");
        loadVendos();
      }
    });
  };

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
      Button.flashSuccess($("vendo-form").querySelector('button[type="submit"]'), "Added", 1000);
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

  window.copyVal = (btn, txt, label) => {
    if (typeof btn === "string") {
      copyText(btn, txt);
      return;
    }
    copyText(txt, label, btn);
  };

  // --- User Logs ---
  let userLogPage = 1;
  let userLogReqSeq = 0;
  let userLogSearchTimer = null;

  function viewUserLogs(uid, name) {
    userLogUserID = uid;
    userLogUserName = name || ("#" + uid);
    userLogPage = 1;
    switchTab("user-logs");
  }

  function renderUserLogChip() {
    const chip = $("ulog-user-chip");
    if (!chip) return;
    if (userLogUserID > 0) {
      chip.innerHTML = `User: ${escapeHTML(userLogUserName)} <button type="button" id="ulog-clear-user" title="Show all users">&times;</button>`;
      chip.classList.remove("hidden");
      $("ulog-clear-user").onclick = () => {
        userLogUserID = 0;
        userLogUserName = "";
        userLogPage = 1;
        loadUserLogs();
      };
    } else {
      chip.classList.add("hidden");
      chip.innerHTML = "";
    }
  }

  function formatLogEventPill(ev) {
    switch (ev) {
      case "login": return `<span class="pill pill-login">Login</span>`;
      case "coin_add": return `<span class="pill pill-coin">Coinslot</span>`;
      case "voucher_redeem": return `<span class="pill pill-voucher">Voucher</span>`;
      case "pause": return `<span class="pill pill-paused">Paused</span>`;
      case "resume": return `<span class="pill pill-active">Resumed</span>`;
      case "session_expire": return `<span class="pill pill-idle">Expired</span>`;
      case "ban": return `<span class="pill pill-banned">Banned</span>`;
      case "unban": return `<span class="pill pill-active">Unbanned</span>`;
      case "admin_time": return `<span class="pill pill-admin">Admin Time</span>`;
      case "merge": return `<span class="pill pill-vip">Merged</span>`;
      default: return `<span class="pill pill-idle">${escapeHTML(ev)}</span>`;
    }
  }

  function buildPageRange(current, totalPages) {
    if (totalPages <= 7) {
      return Array.from({ length: totalPages }, (_, i) => i + 1);
    }
    const pages = [1];
    const start = Math.max(2, current - 1);
    const end = Math.min(totalPages - 1, current + 1);
    if (start > 2) pages.push("...");
    for (let p = start; p <= end; p++) pages.push(p);
    if (end < totalPages - 1) pages.push("...");
    pages.push(totalPages);
    return pages;
  }

  function renderUserLogsPagination(page, perPage, total, totalPages, countOnPage) {
    const infoEl = $("ulog-page-info");
    const navEl = $("ulog-pagination");
    if (!infoEl || !navEl) return;

    if (total === 0) {
      infoEl.textContent = "0 logs";
    } else {
      const startIdx = (page - 1) * perPage + 1;
      const endIdx = Math.min(total, startIdx + Math.max(0, countOnPage - 1));
      infoEl.textContent = `Showing ${startIdx}-${endIdx} of ${total} logs`;
    }

    const items = buildPageRange(page, totalPages);
    let html = `<button type="button" class="page-btn" data-upage="${page - 1}" ${page <= 1 ? "disabled" : ""}>Prev</button>`;
    for (const item of items) {
      if (item === "...") {
        html += `<span class="page-ellipsis">&hellip;</span>`;
      } else {
        html += `<button type="button" class="page-btn${item === page ? " active" : ""}" data-upage="${item}">${item}</button>`;
      }
    }
    html += `<button type="button" class="page-btn" data-upage="${page + 1}" ${page >= totalPages ? "disabled" : ""}>Next</button>`;
    navEl.innerHTML = html;
  }

  $("ulog-filters").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-ulog]");
    if (!btn) return;
    userLogEvent = btn.dataset.ulog;
    userLogPage = 1;
    document.querySelectorAll("#ulog-filters .filter-pill").forEach((b) => b.classList.toggle("active", b === btn));
    loadUserLogs();
  });
  $("ulog-sort").addEventListener("change", () => { userLogPage = 1; loadUserLogs(); });
  $("ulog-days").addEventListener("change", () => { userLogPage = 1; loadUserLogs(); });
  $("ulog-per-page").addEventListener("change", () => { userLogPage = 1; loadUserLogs(); });
  $("ulog-search").addEventListener("input", () => {
    clearTimeout(userLogSearchTimer);
    userLogSearchTimer = setTimeout(() => {
      userLogPage = 1;
      loadUserLogs();
    }, 200);
  });
  $("ulog-pagination").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-upage]");
    if (!btn || btn.disabled) return;
    const next = parseInt(btn.dataset.upage, 10);
    if (!next || next === userLogPage) return;
    userLogPage = next;
    loadUserLogs();
    const wrap = $("tab-user-logs").querySelector(".table-wrap");
    if (wrap) wrap.scrollIntoView({ behavior: "smooth", block: "nearest" });
  });

  async function loadUserLogs() {
    renderUserLogChip();
    const reqID = ++userLogReqSeq;
    const perPage = parseInt($("ulog-per-page").value, 10) || 25;
    const params = new URLSearchParams({
      event: userLogEvent,
      sort: $("ulog-sort").value || "time",
      days: $("ulog-days").value || "7",
      q: $("ulog-search").value.trim(),
      page: String(userLogPage),
      per_page: String(perPage)
    });
    if (userLogUserID > 0) params.set("user_id", String(userLogUserID));
    const data = await api("/api/admin/user-logs?" + params.toString());
    if (reqID !== userLogReqSeq) return;

    const logs = data.logs || [];
    userLogPage = data.page || 1;
    const total = data.total ?? logs.length;
    const totalPages = data.total_pages || 1;
    renderUserLogsPagination(userLogPage, data.per_page || perPage, total, totalPages, logs.length);

    $("user-logs-tbody").innerHTML = logs.map((l) => {
      const srcParts = [];
      if (l.subvendo_code) srcParts.push(l.subvendo_code);
      else if (l.source) srcParts.push(l.source);
      if (l.partner_name) srcParts.push(l.partner_name);
      const subParts = [];
      if (l.user_public_id) subParts.push(`<span class="mono">${escapeHTML(l.user_public_id)}</span>`);
      if (l.device_model) subParts.push(escapeHTML(l.device_model));
      return `
        <tr>
          <td class="muted mono">${new Date(l.created_at).toLocaleString()}</td>
          <td><strong>${escapeHTML(l.user_name || "#" + l.user_id)}</strong>${subParts.length ? `<div class="muted">${subParts.join(" • ")}</div>` : ""}</td>
          <td>${formatLogEventPill(l.event_type)}</td>
          <td class="mono">${escapeHTML(srcParts.join(" • ") || "-")}</td>
          <td><div class="mono">${escapeHTML(l.mac_address || "-")}</div>${l.ip_address ? `<div class="muted mono">${escapeHTML(l.ip_address)}</div>` : ""}</td>
          <td>${escapeHTML(l.detail || "-")}</td>
        </tr>`;
    }).join("") || `<tr><td colspan="6" class="muted" style="text-align:center;padding:18px">No matching activity logs</td></tr>`;
  }

  // --- Sales Log (Partner & Coinslot Cards + Daily Dot Graphs) ---
  function fmtPeso(n) {
    const v = Number(n) || 0;
    return Number.isInteger(v) ? `₱${v}` : `₱${v.toFixed(2)}`;
  }

  function fmtShortDate(iso) {
    const parts = String(iso || "").split("-");
    if (parts.length !== 3) return iso;
    const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
    const m = months[parseInt(parts[1], 10) - 1] || parts[1];
    return `${m} ${parseInt(parts[2], 10)}`;
  }

  function renderSalesDotGraphSVG(series, color, gradId) {
    const pts = (series && series.length) ? series : [{ date: "", amount_php: 0, count: 0 }];
    const w = 320;
    const h = 112;
    const padL = 8;
    const padR = 8;
    const padT = 14;
    const padB = 22;
    const plotW = w - padL - padR;
    const plotH = h - padT - padB;
    const rawMax = Math.max(...pts.map((p) => Number(p.amount_php) || 0), 0);
    const maxVal = rawMax > 0 ? rawMax : 10;
    const stepW = pts.length > 1 ? plotW / (pts.length - 1) : plotW;
    const hitW = pts.length > 1 ? Math.max(12, plotW / pts.length) : plotW;

    const coords = pts.map((p, i) => {
      const amt = Math.max(0, Number(p.amount_php) || 0);
      const x = pts.length === 1 ? padL + plotW / 2 : padL + i * stepW;
      const y = padT + plotH - (amt / maxVal) * plotH;
      return { x: Number(x.toFixed(1)), y: Number(y.toFixed(1)), amt, p, i };
    });

    const linePts = coords.map((c) => `${c.x},${c.y}`).join(" ");
    const baseLineY = (padT + plotH).toFixed(1);
    const midY = (padT + plotH * 0.5).toFixed(1);
    const firstX = coords[0].x;
    const lastX = coords[coords.length - 1].x;
    const areaD = coords.length > 1
      ? `M ${firstX},${baseLineY} L ` + coords.map((c) => `${c.x},${c.y}`).join(" L ") + ` L ${lastX},${baseLineY} Z`
      : "";

    const dotsHTML = coords.map((c) => {
      const r = c.amt > 0 ? 3.5 : 2.3;
      const fill = c.amt > 0 ? color : "var(--surface-2)";
      const stroke = c.amt > 0 ? "var(--surface)" : "var(--border-strong)";
      return `<circle cx="${c.x}" cy="${c.y}" r="${r}" fill="${fill}" stroke="${stroke}" stroke-width="1.4"/>`;
    }).join("");

    const hitsHTML = coords.map((c) => {
      const hx = Math.max(0, c.x - hitW / 2).toFixed(1);
      return `<rect class="sales-dot-hit" data-day-idx="${c.i}" x="${hx}" y="0" width="${hitW.toFixed(1)}" height="${h - 14}"><title>${escapeHTML(fmtShortDate(c.p.date))}: ${fmtPeso(c.amt)} (${c.p.count || 0} sales)</title></rect>`;
    }).join("");

    const midIdx = Math.floor(pts.length / 2);
    const xStart = fmtShortDate(pts[0].date);
    const xMid = pts.length > 4 ? fmtShortDate(pts[midIdx].date) : "";
    const xEnd = pts.length > 1 ? "Today" : xStart;

    return `
      <svg class="sales-graph-svg" viewBox="0 0 ${w} ${h}" aria-hidden="true">
        <defs>
          <linearGradient id="${gradId}" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="${color}" stop-opacity="0.26"/>
            <stop offset="100%" stop-color="${color}" stop-opacity="0.01"/>
          </linearGradient>
        </defs>
        <line x1="${padL}" y1="${padT}" x2="${w - padR}" y2="${padT}" stroke="var(--border)" stroke-dasharray="3 3" stroke-width="1"/>
        <line x1="${padL}" y1="${midY}" x2="${w - padR}" y2="${midY}" stroke="var(--border)" stroke-dasharray="3 3" stroke-width="1"/>
        <line x1="${padL}" y1="${baseLineY}" x2="${w - padR}" y2="${baseLineY}" stroke="var(--border)" stroke-width="1"/>
        <text x="${padL}" y="${padT - 3}" fill="var(--muted)" font-family="var(--font-mono)" font-size="8.5">${rawMax > 0 ? fmtPeso(rawMax) : "₱0"}</text>
        ${areaD ? `<path d="${areaD}" fill="url(#${gradId})"/>` : ""}
        ${coords.length > 1 ? `<polyline fill="none" stroke="${color}" stroke-width="1.9" stroke-linejoin="round" stroke-linecap="round" points="${linePts}"/>` : ""}
        ${dotsHTML}
        <text x="${padL}" y="${h - 5}" fill="var(--muted)" font-family="var(--font-mono)" font-size="8.5">${escapeHTML(xStart)}</text>
        ${xMid ? `<text x="${(w / 2).toFixed(1)}" y="${h - 5}" text-anchor="middle" fill="var(--muted)" font-family="var(--font-mono)" font-size="8.5">${escapeHTML(xMid)}</text>` : ""}
        <text x="${w - padR}" y="${h - 5}" text-anchor="end" fill="var(--muted)" font-family="var(--font-mono)" font-size="8.5">${escapeHTML(xEnd)}</text>
        ${hitsHTML}
      </svg>`;
  }

  function renderSalesFilterChip() {
    const chip = $("sales-filter-chip");
    if (!chip) return;
    if (salesFilterLabel) {
      chip.innerHTML = `${escapeHTML(salesFilterLabel)} <button type="button" id="sales-clear-filter" title="Clear card filter">&times;</button>`;
      chip.classList.remove("hidden");
      $("sales-clear-filter").onclick = () => {
        salesFilterLabel = "";
        salesTxFilter = { subvendo: "", partner: "", type: "" };
        loadSales();
      };
    } else {
      chip.classList.add("hidden");
      chip.innerHTML = "";
    }
  }

  $("sales-view-pills").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-sview]");
    if (!btn) return;
    salesView = btn.dataset.sview;
    if (salesView === "cards") {
      salesFilterLabel = "";
      salesTxFilter = { subvendo: "", partner: "", type: "" };
    }
    document.querySelectorAll("#sales-view-pills .filter-pill").forEach((b) => b.classList.toggle("active", b === btn));
    loadSales();
  });

  $("sales-kind-pills").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-skind]");
    if (!btn) return;
    salesKind = btn.dataset.skind;
    if (salesView === "tx") {
      salesFilterLabel = "";
      salesTxFilter = { subvendo: "", partner: "", type: salesKind === "coinslot" ? "coin" : (salesKind === "partner" ? "voucher" : "") };
    }
    document.querySelectorAll("#sales-kind-pills .filter-pill").forEach((b) => b.classList.toggle("active", b === btn));
    loadSales();
  });

  $("sales-days").addEventListener("change", loadSales);

  async function loadSales() {
    renderSalesFilterChip();
    const days = $("sales-days").value || "14";
    const cardsRes = await api(`/api/admin/sales/cards?days=${encodeURIComponent(days)}&kind=${encodeURIComponent(salesKind)}`);
    cachedPartners = cardsRes.partners || cachedPartners;
    populatePartnerSelects();
    cachedSalesCards = cardsRes.cards || [];
    const sum = cardsRes.summary || {};

    $("sales-summary").innerHTML = [
      ["Total Sales", fmtPeso(sum.total_php)],
      ["Coinslots", `${fmtPeso(sum.coin_php)} (${sum.coin_count || 0})`],
      ["Partners (Vouchers)", `${fmtPeso(sum.voucher_php)} (${sum.voucher_count || 0})`],
      ["Partner Share / Net", `${fmtPeso(sum.partner_share_php)} / ${fmtPeso(sum.owner_net_php)}`]
    ].map(([k, v]) => `
      <div class="sys-meta-cell">
        <div class="k">${k}</div>
        <div class="v" title="${escapeHTML(v)}">${escapeHTML(v)}</div>
      </div>`).join("");

    $("sales-cards-grid").classList.toggle("hidden", salesView !== "cards");
    $("sales-tx-wrap").classList.toggle("hidden", salesView !== "tx");

    if (salesView === "cards") {
      $("sales-cards-grid").innerHTML = cachedSalesCards.map((c, idx) => {
        const isCoin = c.kind === "coinslot";
        const col = isCoin ? "var(--accent)" : "var(--violet)";
        const gradId = `sales-grad-${idx}`;
        const pill = isCoin
          ? (c.code === "direct"
              ? `<span class="pill pill-coin">Direct</span>`
              : `<span class="pill ${c.online ? "pill-online" : "pill-offline"}">${c.online ? "Online" : "Offline"}</span>`)
          : `<span class="pill pill-voucher">Partner</span>`;
        const footLeft = isCoin
          ? `Today: <strong>${fmtPeso(c.today_php)}</strong> • ${c.tx_count} drops`
          : (c.share_pct > 0
              ? `Today: <strong>${fmtPeso(c.today_php)}</strong> • Share ${fmtPeso(c.partner_share_php)} • Net ${fmtPeso(c.owner_net_php)}`
              : `Today: <strong>${fmtPeso(c.today_php)}</strong> • ${c.tx_count} vouchers`);
        return `
          <div class="sales-card" data-card-idx="${idx}" title="Click to view transactions">
            <div class="sales-card-head">
              <div>
                <div class="sales-card-title"><strong>${escapeHTML(c.title)}</strong>${pill}</div>
                <div class="muted mono">${escapeHTML(c.subtitle || "-")}</div>
              </div>
              <div class="sales-card-total">
                <div class="v" style="color:${col}">${fmtPeso(c.total_php)}</div>
                <div class="k">${days}d total</div>
              </div>
            </div>
            ${renderSalesDotGraphSVG(c.series, col, gradId)}
            <div class="sales-card-foot">
              <span>${footLeft}</span>
              <span class="sales-hover-readout">Today: ${fmtPeso(c.today_php)}</span>
            </div>
          </div>`;
      }).join("") || `<div class="card muted" style="grid-column:1/-1;text-align:center;padding:24px">No coinslots or partners configured yet.</div>`;

      $("sales-cards-grid").querySelectorAll(".sales-card").forEach((cardEl) => {
        const c = cachedSalesCards[parseInt(cardEl.dataset.cardIdx, 10)];
        const readout = cardEl.querySelector(".sales-hover-readout");
        const defaultText = `Today: ${fmtPeso(c.today_php)}`;
        cardEl.querySelectorAll(".sales-dot-hit").forEach((hit) => {
          hit.addEventListener("mouseenter", () => {
            const pt = c.series[parseInt(hit.dataset.dayIdx, 10)];
            if (pt && readout) readout.textContent = `${fmtShortDate(pt.date)}: ${fmtPeso(pt.amount_php)} (${pt.count})`;
          });
        });
        cardEl.addEventListener("mouseleave", () => {
          if (readout) readout.textContent = defaultText;
        });
        cardEl.addEventListener("click", () => {
          salesFilterLabel = c.title;
          if (c.kind === "coinslot") {
            salesTxFilter = { subvendo: c.code || "direct", partner: "", type: "coin" };
          } else {
            salesTxFilter = { subvendo: "", partner: c.id > 0 ? String(c.id) : "owner", type: "voucher" };
          }
          salesView = "tx";
          document.querySelectorAll("#sales-view-pills .filter-pill").forEach((b) => b.classList.toggle("active", b.dataset.sview === "tx"));
          loadSales();
        });
      });
      return;
    }

    const effType = salesTxFilter.type || (salesKind === "coinslot" ? "coin" : (salesKind === "partner" ? "voucher" : ""));
    const txParams = new URLSearchParams({
      sales_only: "1",
      days,
      subvendo: salesTxFilter.subvendo || "",
      partner: salesTxFilter.partner || "",
      type: effType,
      limit: "300"
    });
    const txRes = await api("/api/admin/transactions?" + txParams.toString());
    cachedSalesTx = txRes.transactions || [];
    $("sales-tbody").innerHTML = cachedSalesTx.map((t) => `
      <tr>
        <td class="muted mono">${new Date(t.created_at).toLocaleString()}</td>
        <td><strong>${escapeHTML(t.user_name || "#" + t.user_id)}</strong></td>
        <td>${t.type === "coin" ? `<span class="pill pill-coin">Coinslot</span>` : `<span class="pill pill-voucher">Voucher</span>`}</td>
        <td>${escapeHTML(t.type === "voucher" ? (t.partner_name || "Owner / Direct") : "-")}</td>
        <td class="mono">${escapeHTML(t.subvendo_code || (t.type === "voucher" ? (t.note || "-").replace(/^Voucher\s+/i, "") : "Direct"))}</td>
        <td class="mono"><strong>₱${t.amount_php}</strong></td>
        <td class="mono">${fmtSec(t.seconds_delta)}</td>
        <td>${escapeHTML(t.note)}</td>
      </tr>`).join("") || `<tr><td colspan="8" class="muted" style="text-align:center;padding:18px">No matching sales transactions</td></tr>`;
  }

  $("btn-sales-csv").addEventListener("click", () => {
    const csvCell = (v) => `"${String(v ?? "").replace(/"/g, '""')}"`;
    let lines = [];
    const fname = `piso-sales-${salesView}.csv`;
    if (salesView === "cards") {
      lines.push(["Kind", "Name", "Date", "AmountPHP", "TxCount", "Share%"].map(csvCell).join(","));
      cachedSalesCards.forEach((c) => {
        (c.series || []).forEach((pt) => {
          lines.push([c.kind, c.title, pt.date, pt.amount_php, pt.count, c.share_pct || 0].map(csvCell).join(","));
        });
      });
    } else {
      lines.push(["Time", "User", "Channel", "Partner", "SubVendo", "AmountPHP", "SecondsDelta", "Note"].map(csvCell).join(","));
      cachedSalesTx.forEach((t) => {
        lines.push([t.created_at, t.user_name || ("#" + t.user_id), t.type, t.partner_name || "", t.subvendo_code || "", t.amount_php, t.seconds_delta, t.note].map(csvCell).join(","));
      });
    }
    const blob = new Blob([lines.join("\n")], { type: "text/csv;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    triggerDownload(url, fname);
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    Button.flashSuccess($("btn-sales-csv"), "Exported", 1000);
  });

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
      Button.flashSuccess($("qos-form").querySelector('button[type="submit"]'), "Applied", 1000);
      showToast("QoS rules applied live");
    } catch (err) {
      msg.textContent = err.message;
      msg.className = "err";
      showToast(err.message, "error");
    }
  });

  // --- Portal Configuration ---
  const PORTAL_PRESETS = {
    midnight: {
      bg_color: "#0f172a",
      surface_color: "#1e293b",
      border_color: "#334155",
      text_color: "#f8fafc",
      muted_color: "#94a3b8",
      accent_color: "#3b82f6",
      radius_px: 14,
      font_style: "system"
    },
    emerald: {
      bg_color: "#090b0f",
      surface_color: "#11161f",
      border_color: "#222a36",
      text_color: "#f1f5f9",
      muted_color: "#94a3b8",
      accent_color: "#10b981",
      radius_px: 12,
      font_style: "modern"
    },
    amber: {
      bg_color: "#120f0c",
      surface_color: "#1c1712",
      border_color: "#362b21",
      text_color: "#fef3c7",
      muted_color: "#d6b88d",
      accent_color: "#f59e0b",
      radius_px: 14,
      font_style: "system"
    },
    light: {
      bg_color: "#f1f5f9",
      surface_color: "#ffffff",
      border_color: "#cbd5e1",
      text_color: "#0f172a",
      muted_color: "#64748b",
      accent_color: "#2563eb",
      radius_px: 14,
      font_style: "modern"
    }
  };

  const PORTAL_COLOR_PAIRS = [
    ["bg_color", "pc-bg-color", "pc-bg-hex"],
    ["surface_color", "pc-surface-color", "pc-surface-hex"],
    ["border_color", "pc-border-color", "pc-border-hex"],
    ["text_color", "pc-text-color", "pc-text-hex"],
    ["muted_color", "pc-muted-color", "pc-muted-hex"],
    ["accent_color", "pc-accent-color", "pc-accent-hex"]
  ];

  let portalDefaults = null;
  let activePortalPreset = "midnight";

  function syncPortalPresetPills() {
    document.querySelectorAll("#pc-presets .filter-pill").forEach((btn) => {
      btn.classList.toggle("active", btn.dataset.preset === activePortalPreset);
    });
  }

  function applyPortalFormValues(cfg) {
    if (!cfg) return;
    $("pc-title").value = cfg.title || "Piso WiFi";
    cachedPortalTitle = $("pc-title").value.trim() || "Piso WiFi";
    $("pc-subtitle").value = cfg.subtitle || "";
    $("pc-coin-label").value = cfg.insert_coin_label || "Insert Coin";
    $("pc-footer").value = cfg.footer_text || "";
    $("pc-announcement").value = cfg.announcement || "";
    Select.setValue($("pc-ann-tone"), cfg.announcement_tone || "info");
    $("pc-allow-pause").checked = cfg.allow_pause !== false;
    $("pc-show-user-info").checked = cfg.show_user_info !== false;
    $("pc-show-rates").checked = cfg.show_rates !== false;
    $("pc-show-voucher").checked = cfg.show_voucher_input !== false;

    for (const [key, pickerId, hexId] of PORTAL_COLOR_PAIRS) {
      const col = cfg[key] || "#0f172a";
      $(pickerId).value = col;
      $(hexId).value = col;
    }

    $("pc-radius").value = typeof cfg.radius_px === "number" ? cfg.radius_px : 14;
    Select.setValue($("pc-font"), cfg.font_style || "system");
    $("pc-custom-css").value = cfg.custom_css || "";

    activePortalPreset = cfg.theme_preset || "custom";
    syncPortalPresetPills();
    pushPortalPreview();
  }

  function readPortalFormValues() {
    const normHex = (hexId, pickerId) => {
      const v = $(hexId).value.trim();
      return /^#[0-9a-f]{6}$/i.test(v) ? v.toLowerCase() : $(pickerId).value;
    };
    return {
      title: $("pc-title").value.trim() || "Piso WiFi",
      subtitle: $("pc-subtitle").value.trim(),
      insert_coin_label: $("pc-coin-label").value.trim() || "Insert Coin",
      footer_text: $("pc-footer").value.trim(),
      announcement: $("pc-announcement").value.trim(),
      announcement_tone: $("pc-ann-tone").value || "info",
      allow_pause: Boolean($("pc-allow-pause").checked),
      show_user_info: Boolean($("pc-show-user-info").checked),
      show_rates: Boolean($("pc-show-rates").checked),
      show_voucher_input: Boolean($("pc-show-voucher").checked),
      theme_preset: activePortalPreset,
      bg_color: normHex("pc-bg-hex", "pc-bg-color"),
      surface_color: normHex("pc-surface-hex", "pc-surface-color"),
      border_color: normHex("pc-border-hex", "pc-border-color"),
      text_color: normHex("pc-text-hex", "pc-text-color"),
      muted_color: normHex("pc-muted-hex", "pc-muted-color"),
      accent_color: normHex("pc-accent-hex", "pc-accent-color"),
      radius_px: Math.max(0, Math.min(28, parseInt($("pc-radius").value, 10) || 0)),
      font_style: $("pc-font").value || "system",
      custom_css: $("pc-custom-css").value
    };
  }

  function pushPortalPreview() {
    const frame = $("portal-preview-frame");
    if (!frame || !frame.contentWindow) return;
    frame.contentWindow.postMessage({
      type: "piso-portal-preview",
      config: readPortalFormValues()
    }, "*");
  }

  window.addEventListener("message", (ev) => {
    if (ev.data && ev.data.type === "piso-portal-preview-ready") {
      pushPortalPreview();
    }
  });

  $("pc-presets").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-preset]");
    if (!btn) return;
    const preset = PORTAL_PRESETS[btn.dataset.preset];
    if (!preset) return;
    activePortalPreset = btn.dataset.preset;
    syncPortalPresetPills();
    for (const [key, pickerId, hexId] of PORTAL_COLOR_PAIRS) {
      $(pickerId).value = preset[key];
      $(hexId).value = preset[key];
    }
    $("pc-radius").value = preset.radius_px;
    Select.setValue($("pc-font"), preset.font_style);
    pushPortalPreview();
  });

  for (const [, pickerId, hexId] of PORTAL_COLOR_PAIRS) {
    $(pickerId).addEventListener("input", () => {
      $(hexId).value = $(pickerId).value;
      activePortalPreset = "custom";
      syncPortalPresetPills();
      pushPortalPreview();
    });
    $(hexId).addEventListener("input", () => {
      const v = $(hexId).value.trim();
      if (/^#[0-9a-f]{6}$/i.test(v)) {
        $(pickerId).value = v.toLowerCase();
        activePortalPreset = "custom";
        syncPortalPresetPills();
        pushPortalPreview();
      }
    });
  }

  $("portal-config-form").addEventListener("input", (e) => {
    if (e.target && e.target.id === "pc-title") {
      cachedPortalTitle = e.target.value.trim() || "Piso WiFi";
    }
    pushPortalPreview();
  });
  $("portal-config-form").addEventListener("change", pushPortalPreview);

  $("btn-pc-reset").addEventListener("click", () => {
    if (portalDefaults) applyPortalFormValues(portalDefaults);
    else applyPortalFormValues(Object.assign({
      title: "Piso WiFi",
      subtitle: "",
      announcement: "",
      announcement_tone: "info",
      allow_pause: true,
      show_user_info: true,
      show_rates: true,
      show_voucher_input: true,
      insert_coin_label: "Insert Coin",
      footer_text: "",
      theme_preset: "midnight",
      custom_css: ""
    }, PORTAL_PRESETS.midnight));
    showToast("Reset to default styling (save to publish)");
  });

  $("portal-config-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const payload = readPortalFormValues();
    try {
      const data = await api("/api/admin/portal-config", {
        method: "PUT",
        body: JSON.stringify(payload)
      });
      if (data && data.portal) applyPortalFormValues(data.portal);
      Button.flashSuccess($("btn-pc-save"), "Published", 1000);
      showToast("Portal configuration published");
    } catch (err) {
      showToast(err.message, "error");
    }
  });

  async function loadPortalConfig() {
    const frame = $("portal-preview-frame");
    if (frame && frame.getAttribute("src") === "about:blank") {
      frame.setAttribute("src", "/?preview=1");
    }
    const data = await api("/api/admin/portal-config");
    portalDefaults = data.defaults || null;
    applyPortalFormValues(data.portal);
  }

  // --- Settings ---
  $("btn-goto-portal-cfg").addEventListener("click", () => switchTab("portal"));

  async function loadSettings() {
    const data = await api("/api/admin/settings");
    if (data.settings && data.settings.portal_title) {
      cachedPortalTitle = data.settings.portal_title;
    }
    $("set-up").value = data.config.session.default_up_kbps;
    $("set-down").value = data.config.session.default_down_kbps;
  }

  $("settings-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    try {
      await api("/api/admin/settings", {
        method: "PUT",
        body: JSON.stringify({
          default_up_kbps: parseInt($("set-up").value, 10),
          default_down_kbps: parseInt($("set-down").value, 10),
          new_password: $("set-pw").value
        })
      });
      $("set-pw").value = "";
      Button.flashSuccess($("settings-form").querySelector('button[type="submit"]'), "Saved", 1000);
      showToast("Settings saved");
    } catch (err) {
      showToast(err.message, "error");
    }
  });

  // --- System & Manual Update ---
  function triggerDownload(url, filename) {
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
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
      <div class="sys-info-item">
        <div><div class="k">${k}</div><div class="v" title="${escapeHTML(v)}">${escapeHTML(v)}</div></div>
        <div class="kpi-tile ${tile}">${icon(ic)}</div>
      </div>`).join("");

    const warn = $("sys-rollback-warn");
    if (st.last_rollback_log) {
      warn.textContent = "Previous update failed to start and was automatically rolled back: " + st.last_rollback_log;
      warn.classList.remove("hidden");
    } else {
      warn.classList.add("hidden");
    }
  }

  function pollUntilRestarted() {
    const poll = setInterval(async () => {
      try {
        const check = await fetch("/api/admin/system/status");
        if (check.ok) {
          clearInterval(poll);
          location.reload();
        }
      } catch {}
    }, 1500);
  }

  function openUpdateDialog(file) {
    const bd = $("modal-backdrop");
    let busy = true;
    let stageId = "";
    let backupId = "";

    const renderFrame = (bodyHTML, footHTML = "") => {
      bd.innerHTML = `
        <div class="modal-card" role="dialog" aria-modal="true">
          <div class="modal-head">
            <div class="modal-title">${icon("upload-simple-fill")} <span>System Update</span></div>
          </div>
          ${bodyHTML}
          ${footHTML ? `<div class="modal-foot">${footHTML}</div>` : ""}
        </div>`;
      bd.classList.remove("hidden");
      bd.onclick = (e) => { if (e.target === bd && !busy) closeModal(); };
    };

    renderFrame(
      `<p class="muted" style="font-size:0.85rem">Uploading and verifying <strong>${escapeHTML(file.name)}</strong> (Ed25519 signature, SHA-256, and live DB pre-flight self-test)...</p>`
    );

    (async () => {
      try {
        const fd = new FormData();
        fd.append("file", file);
        const res = await fetch("/api/admin/update/stage", { method: "POST", body: fd });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(data.error || "Verification failed");

        busy = false;
        stageId = data.stage_id;
        const m = data.manifest || {};
        const c = data.checks || {};

        renderFrame(
          `
            <div class="verify-box">
              <div><strong>Target Version:</strong> <span class="mono">v${escapeHTML(m.version)} (${escapeHTML(m.arch)})</span></div>
              ${m.notes ? `<div><strong>Notes:</strong> ${escapeHTML(m.notes)}</div>` : ""}
              <div class="ok-msg">${icon("check-circle-fill", "icon-sm")} Ed25519 Signature: ${c.signature_ok ? "Verified" : "Failed"}</div>
              <div class="ok-msg">${icon("check-circle-fill", "icon-sm")} Architecture &amp; SHA-256: ${c.arch_ok && c.sha256_ok ? "Verified" : "Failed"}</div>
              <div class="ok-msg">${icon("check-circle-fill", "icon-sm")} Live DB Pre-Flight Self-Test: ${escapeHTML(data.self_test_output || "PASS")}</div>
            </div>
            <div class="form-stack">
              <p class="muted"><strong>Pre-Update Backup (Required):</strong> Download a full snapshot before swapping binaries.</p>
              <div class="form-row">
                <button id="m-upd-backup-btn" type="button" class="btn btn-primary">
                  ${icon("download-simple-fill", "icon-sm")} Download Full Backup (.tar.gz)
                </button>
                <span id="m-upd-backup-status" class="muted"></span>
              </div>
              <label class="toggle-row">
                <span>I have saved the backup file on my device</span>
                <input id="m-upd-backup-ok" type="checkbox" disabled>
              </label>
              <div id="m-upd-apply-status" class="muted"></div>
            </div>
          `,
          `
            <button type="button" id="upd-modal-cancel" class="btn">Cancel</button>
            <button type="button" id="m-upd-apply-btn" class="btn btn-primary" disabled>
              ${icon("shield-check-fill", "icon-sm")} Apply Update
            </button>
          `
        );

        const syncModalApply = () => {
          $("m-upd-apply-btn").disabled = busy || !(backupId && $("m-upd-backup-ok").checked && stageId);
        };

        $("upd-modal-cancel").onclick = () => { if (!busy) closeModal(); };
        $("m-upd-backup-ok").addEventListener("change", syncModalApply);

        $("m-upd-backup-btn").addEventListener("click", async () => {
          const st = $("m-upd-backup-status");
          st.textContent = "Creating snapshot...";
          st.className = "muted";
          try {
            const b = await api("/api/admin/backup/prepare", { method: "POST" });
            backupId = b.backup_id;
            triggerDownload(b.download_url, b.filename);
            $("m-upd-backup-ok").disabled = false;
            $("m-upd-backup-ok").checked = false;
            st.textContent = `Saved ${b.filename} (${Math.round(b.size_bytes / 1024)} KB)`;
            st.className = "ok-msg";
            showToast("Backup ready and downloaded");
            syncModalApply();
          } catch (err) {
            st.textContent = err.message;
            st.className = "err";
            showToast(err.message, "error");
          }
        });

        $("m-upd-apply-btn").addEventListener("click", async () => {
          const st = $("m-upd-apply-status");
          busy = true;
          syncModalApply();
          $("upd-modal-cancel").disabled = true;
          $("m-upd-backup-btn").disabled = true;
          st.textContent = "Applying update...";
          st.className = "muted";
          try {
            const res = await api("/api/admin/update/apply", {
              method: "POST",
              body: JSON.stringify({
                stage_id: stageId,
                backup_id: backupId,
                confirmed_saved: $("m-upd-backup-ok").checked
              })
            });
            if (res.restarting) {
              st.textContent = `Swapped to v${res.to_version}. Restarting service...`;
              st.className = "ok-msg";
              pollUntilRestarted();
            } else {
              busy = false;
              showToast(`Updated to v${res.to_version}`);
              closeModal();
              loadSystem();
              loadSidebarMeta();
            }
          } catch (err) {
            busy = false;
            $("upd-modal-cancel").disabled = false;
            $("m-upd-backup-btn").disabled = false;
            st.textContent = err.message;
            st.className = "err";
            showToast(err.message, "error");
            syncModalApply();
          }
        });
      } catch (err) {
        busy = false;
        showToast(err.message, "error");
        renderFrame(
          `
            <div class="err" style="display:flex;align-items:center;gap:6px">${icon("x-circle-fill", "icon-sm")} <span>${escapeHTML(err.message)}</span></div>
            <p class="muted" style="margin-top:8px">Nothing on the current system was modified.</p>
          `,
          `<button type="button" id="upd-modal-close" class="btn">Close</button>`
        );
        $("upd-modal-close").onclick = closeModal;
      }
    })();
  }

  $("btn-start-update").addEventListener("click", () => {
    const input = $("update-file");
    input.value = "";
    input.click();
  });

  $("update-file").addEventListener("change", (e) => {
    const file = e.target.files && e.target.files[0];
    if (file) openUpdateDialog(file);
  });

  $("btn-standalone-backup").addEventListener("click", async () => {
    const st = $("backup-restore-status");
    st.textContent = "Creating snapshot...";
    st.className = "muted";
    try {
      const data = await api("/api/admin/backup/prepare", { method: "POST" });
      triggerDownload(data.download_url, data.filename);
      st.textContent = `Saved ${data.filename} (${Math.round(data.size_bytes / 1024)} KB)`;
      st.className = "ok-msg";
      Button.flashSuccess($("btn-standalone-backup"), "Saved", 1000);
      showToast("Backup ready and downloaded");
    } catch (err) {
      st.textContent = err.message;
      st.className = "err";
      showToast(err.message, "error");
    }
  });

  $("btn-standalone-restore").addEventListener("click", () => {
    const input = $("restore-file");
    input.value = "";
    input.click();
  });

  $("restore-file").addEventListener("change", (e) => {
    const file = e.target.files && e.target.files[0];
    if (!file) return;
    const st = $("backup-restore-status");
    confirmDialog({
      title: "Restore from Backup?",
      message: `Verify SQLite integrity and restore from "${file.name}"? This replaces the current database, config.yaml, and custom portal files.`,
      confirmLabel: "Restore Backup",
      danger: true,
      onConfirm: async () => {
        st.textContent = "Verifying SQLite integrity and restoring...";
        st.className = "muted";
        const fd = new FormData();
        fd.append("file", file);
        const res = await fetch("/api/admin/backup/restore", { method: "POST", body: fd });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(data.error || "Restore failed");
        st.textContent = data.restarting ? "Restored! Service restarting..." : "Backup restored!";
        st.className = "ok-msg";
        showToast("Backup restored");
        if (data.restarting) pollUntilRestarted();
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
  $("btn-term-clear").addEventListener("click", () => {
    if (term) term.clear();
    Button.flashSuccess($("btn-term-clear"), "Cleared", 1000);
  });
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

  setInterval(() => {
    if (currentTab === "overview" && !$("app-view").classList.contains("hidden") && !document.hidden) {
      loadOverview().catch(() => {});
    }
  }, 5000);

  window.PisoUI.enhanceAll(document);

  // Boot check
  api("/api/admin/overview").then(() => showApp()).catch(() => showLogin());
})();
