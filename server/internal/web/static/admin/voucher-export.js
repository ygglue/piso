(function () {
  function esc(s) {
    return String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }

  function sanitizeFileName(name) {
    return String(name || "vouchers")
      .trim()
      .replace(/\s+/g, "_")
      .replace(/[:/\\?*"<>|]+/g, "-");
  }

  function fmtDuration(sec) {
    sec = Math.max(0, Number(sec) || 0);
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    if (h > 0 && m > 0) return `${h}h ${m}m`;
    if (h > 0) return `${h} Hour${h > 1 ? "s" : ""}`;
    return `${m} Min${m === 1 ? "" : "s"}`;
  }

  function csvCell(v) {
    return `"${String(v ?? "").replace(/"/g, '""')}"`;
  }

  function toCSV(batch, vouchers) {
    const fileLabel = (batch && batch.name) || new Date().toISOString().slice(0, 19).replace("T", " ");
    const fileName = `${sanitizeFileName(fileLabel)}.csv`;
    const lines = [
      ["Code", "Duration", "Seconds", "PricePHP", "Partner", "Status", "File", "CreatedAt"].map(csvCell).join(",")
    ];
    (vouchers || []).forEach((v) => {
      lines.push([
        v.code,
        fmtDuration(v.duration_seconds),
        v.duration_seconds,
        v.amount_php || 0,
        v.partner_name || (batch && batch.partner_name) || "Owner / Direct",
        v.redeemed_at ? `Redeemed (${v.redeemed_by_name || v.redeemed_by_user_id || ""})` : "Unused",
        fileLabel,
        v.created_at || (batch && batch.created_at) || ""
      ].map(csvCell).join(","));
    });
    const blob = new Blob([lines.join("\n")], { type: "text/csv;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = fileName;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  // Modular PDF / printable ticket layout (easily swappable with a custom repo template)
  function renderTicketGridHTML(batch, vouchers, portalTitle) {
    const title = portalTitle || "Piso WiFi";
    const batchName = (batch && batch.name) || "Vouchers";
    const partnerLabel = (batch && batch.partner_name) || "Owner / Direct";
    const list = vouchers || [];

    const cardsHTML = list.map((v) => {
      const priceText = (v.amount_php || (batch && batch.amount_php) || 0) > 0
        ? `₱${v.amount_php || batch.amount_php}`
        : "FREE";
      const durText = fmtDuration(v.duration_seconds);
      const pName = v.partner_name || partnerLabel;
      const statusBadge = v.redeemed_at ? `<span class="tag used">USED</span>` : "";
      return `
        <div class="ticket">
          <div class="t-top">
            <span class="t-brand">${esc(title)}</span>
            <span class="t-price">${esc(priceText)} ${statusBadge}</span>
          </div>
          <div class="t-code">${esc(v.code)}</div>
          <div class="t-meta">
            <span>${esc(durText)}</span>
            <span>${esc(pName)}</span>
          </div>
          <div class="t-foot">${esc(batchName)}</div>
        </div>`;
    }).join("");

    return `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="UTF-8">
  <title>${esc(sanitizeFileName(batchName))}</title>
  <style>
    @page { size: A4 portrait; margin: 10mm; }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
      color: #111827;
      background: #fff;
    }
    .sheet-head {
      display: flex;
      justify-content: space-between;
      align-items: baseline;
      border-bottom: 1.5px solid #111827;
      padding-bottom: 6px;
      margin-bottom: 10px;
      font-size: 12px;
    }
    .sheet-head h1 { margin: 0; font-size: 15px; }
    .sheet-meta { color: #4b5563; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 11px; }
    .grid {
      display: grid;
      grid-template-columns: repeat(3, 1fr);
      gap: 7px;
    }
    .ticket {
      border: 1px dashed #6b7280;
      border-radius: 6px;
      padding: 9px 10px;
      break-inside: avoid;
      page-break-inside: avoid;
      display: flex;
      flex-direction: column;
      gap: 5px;
    }
    .t-top {
      display: flex;
      justify-content: space-between;
      align-items: center;
      font-size: 10px;
      font-weight: 700;
      text-transform: uppercase;
      letter-spacing: 0.04em;
      color: #374151;
    }
    .t-price {
      background: #111827;
      color: #fff;
      padding: 1px 6px;
      border-radius: 999px;
      font-size: 10px;
    }
    .tag.used {
      background: #dc2626;
      color: #fff;
      padding: 0 4px;
      border-radius: 3px;
      margin-left: 3px;
    }
    .t-code {
      font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
      font-size: 16px;
      font-weight: 800;
      letter-spacing: 0.06em;
      text-align: center;
      padding: 6px 4px;
      border: 1px solid #d1d5db;
      border-radius: 4px;
      background: #f9fafb;
    }
    .t-meta {
      display: flex;
      justify-content: space-between;
      font-size: 10.5px;
      font-weight: 600;
      color: #1f2937;
    }
    .t-foot {
      font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
      font-size: 9px;
      color: #6b7280;
      text-align: right;
    }
  </style>
</head>
<body>
  <div class="sheet-head">
    <h1>${esc(title)} — Vouchers</h1>
    <div class="sheet-meta">${esc(batchName)} • ${esc(partnerLabel)} • ${list.length} codes</div>
  </div>
  <div class="grid">${cardsHTML}</div>
</body>
</html>`;
  }

  function toPDF(batch, vouchers, portalTitle) {
    const html = renderTicketGridHTML(batch, vouchers, portalTitle);
    const prevTitle = document.title;
    const pdfName = sanitizeFileName((batch && batch.name) || "vouchers");

    const iframe = document.createElement("iframe");
    iframe.style.position = "fixed";
    iframe.style.right = "0";
    iframe.style.bottom = "0";
    iframe.style.width = "0";
    iframe.style.height = "0";
    iframe.style.border = "0";
    document.body.appendChild(iframe);

    const doc = iframe.contentWindow.document;
    doc.open();
    doc.write(html);
    doc.close();

    setTimeout(() => {
      try {
        document.title = pdfName;
        iframe.contentWindow.focus();
        iframe.contentWindow.print();
      } finally {
        setTimeout(() => {
          document.title = prevTitle;
          iframe.remove();
        }, 600);
      }
    }, 60);
  }

  window.PisoVoucherExport = { sanitizeFileName, toCSV, toPDF, renderTicketGridHTML };
})();
