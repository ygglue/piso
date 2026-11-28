(function () {
  const $ = (id) => document.getElementById(id);

  function icon(name, cls = "") {
    return `<svg class="icon ${cls}" aria-hidden="true"><use href="/admin/icons.svg?v=3#ph-${name}"></use></svg>`;
  }

  function escapeHTML(s) {
    return String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }

  function escapeAttr(s) {
    return String(s ?? "").replace(/'/g, "\\'");
  }

  // --- Toast Component ---
  const Toast = {
    show(msg, kind = "success") {
      const stack = $("toast-stack");
      if (!stack) return;
      const item = document.createElement("div");
      item.className = `toast-item toast-${kind}`;
      const ic = kind === "error" ? "x-circle-fill" : kind === "info" ? "warning-fill" : "check-circle-fill";
      const col = kind === "error" ? "var(--danger)" : kind === "info" ? "var(--accent)" : "var(--success)";
      item.innerHTML = `<span style="color:${col}">${icon(ic)}</span><span>${escapeHTML(msg)}</span>`;
      stack.appendChild(item);
      setTimeout(() => { item.remove(); }, 3400);
    }
  };

  // --- Floating Action Menu Component ---
  let activeMenuAnchor = null;
  const Menu = {
    close() {
      const m = $("row-menu");
      if (m) {
        m.classList.add("hidden");
        m.innerHTML = "";
      }
      activeMenuAnchor = null;
    },
    open(anchorBtn, items) {
      const m = $("row-menu");
      if (!m) return;
      if (activeMenuAnchor === anchorBtn && !m.classList.contains("hidden")) {
        Menu.close();
        return;
      }
      Select.close();
      activeMenuAnchor = anchorBtn;
      m.innerHTML = items.map((it, idx) => {
        if (it.divider) return `<div class="dropdown-divider"></div>`;
        const cls = it.danger ? "dropdown-item dropdown-item-danger" : "dropdown-item";
        return `<button type="button" class="${cls}" data-ui-menu-idx="${idx}">${icon(it.icon, "icon-sm")}<span>${escapeHTML(it.label)}</span></button>`;
      }).join("");
      m.classList.remove("hidden");

      const rect = anchorBtn.getBoundingClientRect();
      const mw = m.offsetWidth || 170;
      const mh = m.offsetHeight || 200;
      let left = Math.max(8, rect.right - mw);
      let top = rect.bottom + 4;
      if (top + mh > window.innerHeight - 10) {
        top = Math.max(8, rect.top - mh - 4);
      }
      m.style.left = left + "px";
      m.style.top = top + "px";

      m.querySelectorAll("button[data-ui-menu-idx]").forEach((btn) => {
        const it = items[parseInt(btn.dataset.uiMenuIdx, 10)];
        btn.onclick = () => {
          Menu.close();
          if (it && typeof it.onClick === "function") it.onClick();
        };
      });
    }
  };

  // --- Custom Select Component ---
  let openSelectState = null; // { selectEl, wrap, trigger, menu, activeIndex }
  const selectRecords = new WeakMap();

  const caretSVG = `<svg class="ui-select-caret" viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
  const checkSVG = `<svg class="ui-select-check" viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M3.5 8.5l3 3 6-6.5" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg>`;

  function closeOpenSelect() {
    if (!openSelectState) return;
    const { trigger, menu } = openSelectState;
    trigger.setAttribute("aria-expanded", "false");
    menu.remove();
    openSelectState = null;
  }

  function syncSelect(selectEl) {
    const rec = selectRecords.get(selectEl);
    if (!rec) return;
    const opt = selectEl.options[selectEl.selectedIndex] || selectEl.options[0];
    rec.label.textContent = opt ? opt.textContent : "";
    rec.trigger.disabled = !!selectEl.disabled;
    if (openSelectState && openSelectState.selectEl === selectEl) {
      closeOpenSelect();
    }
  }

  function positionSelectMenu(trigger, menu) {
    const rect = trigger.getBoundingClientRect();
    const minW = Math.max(rect.width, 150);
    menu.style.minWidth = minW + "px";
    menu.style.maxWidth = Math.max(minW, Math.min(340, window.innerWidth - 16)) + "px";

    const mh = menu.offsetHeight || 160;
    const mw = menu.offsetWidth || minW;
    let left = Math.min(rect.left, window.innerWidth - mw - 8);
    left = Math.max(8, left);
    let top = rect.bottom + 4;
    if (top + mh > window.innerHeight - 8 && rect.top > mh + 12) {
      top = Math.max(8, rect.top - mh - 4);
    }
    menu.style.left = left + "px";
    menu.style.top = top + "px";
  }

  function openSelectMenu(selectEl) {
    const rec = selectRecords.get(selectEl);
    if (!rec || selectEl.disabled) return;
    if (openSelectState && openSelectState.selectEl === selectEl) {
      closeOpenSelect();
      return;
    }
    closeOpenSelect();
    Menu.close();

    const menu = document.createElement("div");
    menu.className = "ui-select-menu";
    menu.setAttribute("role", "listbox");

    const opts = Array.from(selectEl.options);
    opts.forEach((o, i) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "ui-select-option" + (i === selectEl.selectedIndex ? " is-selected" : "");
      btn.setAttribute("role", "option");
      btn.setAttribute("aria-selected", i === selectEl.selectedIndex ? "true" : "false");
      btn.disabled = !!o.disabled;
      btn.dataset.idx = String(i);
      btn.innerHTML = `<span style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${escapeHTML(o.textContent)}</span>${checkSVG}`;
      btn.addEventListener("click", (e) => {
        e.stopPropagation();
        chooseSelectOption(selectEl, i);
      });
      menu.appendChild(btn);
    });

    document.body.appendChild(menu);
    rec.trigger.setAttribute("aria-expanded", "true");
    openSelectState = {
      selectEl,
      wrap: rec.wrap,
      trigger: rec.trigger,
      menu,
      activeIndex: Math.max(0, selectEl.selectedIndex)
    };
    positionSelectMenu(rec.trigger, menu);

    const selectedBtn = menu.querySelector(".ui-select-option.is-selected");
    if (selectedBtn && typeof selectedBtn.scrollIntoView === "function") {
      selectedBtn.scrollIntoView({ block: "nearest" });
    }
  }

  function chooseSelectOption(selectEl, idx) {
    if (idx < 0 || idx >= selectEl.options.length) return;
    const changed = selectEl.selectedIndex !== idx;
    selectEl.selectedIndex = idx;
    const rec = selectRecords.get(selectEl);
    closeOpenSelect();
    syncSelect(selectEl);
    if (rec) rec.trigger.focus();
    if (changed) {
      selectEl.dispatchEvent(new Event("change", { bubbles: true }));
    }
  }

  function moveActiveOption(delta) {
    if (!openSelectState) return;
    const { menu } = openSelectState;
    const btns = Array.from(menu.querySelectorAll(".ui-select-option"));
    if (!btns.length) return;
    let idx = openSelectState.activeIndex;
    for (let step = 0; step < btns.length; step++) {
      idx = (idx + delta + btns.length) % btns.length;
      if (!btns[idx].disabled) break;
    }
    openSelectState.activeIndex = idx;
    btns.forEach((b, i) => b.classList.toggle("is-active", i === idx));
    if (typeof btns[idx].scrollIntoView === "function") {
      btns[idx].scrollIntoView({ block: "nearest" });
    }
  }

  const Select = {
    enhance(selectEl) {
      if (!selectEl || selectEl.tagName !== "SELECT" || selectRecords.has(selectEl)) return;
      selectEl.classList.add("ui-select-native");
      selectEl.tabIndex = -1;
      selectEl.setAttribute("aria-hidden", "true");

      const wrap = document.createElement("span");
      wrap.className = "ui-select";
      const trigger = document.createElement("button");
      trigger.type = "button";
      trigger.className = "ui-select-trigger";
      trigger.setAttribute("aria-haspopup", "listbox");
      trigger.setAttribute("aria-expanded", "false");
      if (selectEl.getAttribute("aria-label")) {
        trigger.setAttribute("aria-label", selectEl.getAttribute("aria-label"));
      }
      const label = document.createElement("span");
      label.className = "ui-select-label";
      trigger.appendChild(label);
      trigger.insertAdjacentHTML("beforeend", caretSVG);

      selectEl.parentNode.insertBefore(wrap, selectEl);
      wrap.appendChild(selectEl);
      wrap.appendChild(trigger);

      selectRecords.set(selectEl, { wrap, trigger, label });
      syncSelect(selectEl);

      trigger.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        openSelectMenu(selectEl);
      });

      trigger.addEventListener("keydown", (e) => {
        if (e.key === "ArrowDown" || e.key === "ArrowUp") {
          e.preventDefault();
          if (!openSelectState || openSelectState.selectEl !== selectEl) {
            openSelectMenu(selectEl);
          } else {
            moveActiveOption(e.key === "ArrowDown" ? 1 : -1);
          }
        } else if (e.key === "Enter" || e.key === " ") {
          if (openSelectState && openSelectState.selectEl === selectEl) {
            e.preventDefault();
            chooseSelectOption(selectEl, openSelectState.activeIndex);
          }
        } else if (e.key === "Escape" && openSelectState && openSelectState.selectEl === selectEl) {
          e.preventDefault();
          e.stopPropagation();
          closeOpenSelect();
        }
      });

      selectEl.addEventListener("change", () => syncSelect(selectEl));
      if (selectEl.form) {
        selectEl.form.addEventListener("reset", () => setTimeout(() => syncSelect(selectEl), 0));
      }
      const mo = new MutationObserver(() => syncSelect(selectEl));
      mo.observe(selectEl, { childList: true, subtree: true, attributes: true, attributeFilter: ["disabled"] });
    },
    enhanceAll(root = document) {
      if (!root) return;
      root.querySelectorAll("select").forEach((s) => Select.enhance(s));
    },
    sync(selectEl) {
      syncSelect(selectEl);
    },
    syncAll(root = document) {
      if (!root) return;
      root.querySelectorAll("select").forEach((s) => syncSelect(s));
    },
    setValue(selectEl, value) {
      if (!selectEl) return;
      selectEl.value = value;
      syncSelect(selectEl);
    },
    close: closeOpenSelect
  };

  // --- Custom Number Input Stepper Component ---
  const enhancedNumbers = new WeakSet();
  const upChevronSVG = `<svg viewBox="0 0 12 12" fill="none" aria-hidden="true"><path d="M2.5 7.5L6 4l3.5 3.5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
  const downChevronSVG = `<svg viewBox="0 0 12 12" fill="none" aria-hidden="true"><path d="M2.5 4.5L6 8l3.5-3.5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"/></svg>`;

  function stepNumberInput(inputEl, dir) {
    if (!inputEl || inputEl.disabled || inputEl.readOnly) return;
    const stepRaw = parseFloat(inputEl.step);
    const step = Number.isFinite(stepRaw) && stepRaw > 0 ? stepRaw : 1;
    const minVal = inputEl.min !== "" ? parseFloat(inputEl.min) : null;
    const maxVal = inputEl.max !== "" ? parseFloat(inputEl.max) : null;
    const curRaw = parseFloat(inputEl.value);
    const base = Number.isFinite(curRaw) ? curRaw : (minVal !== null ? minVal : 0);
    let next = Math.round((base + dir * step) * 1e9) / 1e9;
    if (minVal !== null && Number.isFinite(minVal) && next < minVal) next = minVal;
    if (maxVal !== null && Number.isFinite(maxVal) && next > maxVal) next = maxVal;
    inputEl.value = String(next);
    inputEl.focus();
    inputEl.dispatchEvent(new Event("input", { bubbles: true }));
    inputEl.dispatchEvent(new Event("change", { bubbles: true }));
  }

  const NumberInput = {
    enhance(inputEl) {
      if (!inputEl || inputEl.tagName !== "INPUT" || inputEl.type !== "number" || enhancedNumbers.has(inputEl)) return;
      enhancedNumbers.add(inputEl);

      const wrap = document.createElement("span");
      wrap.className = "ui-number" + (inputEl.disabled ? " is-disabled" : "");
      if (inputEl.style.width) {
        wrap.style.width = inputEl.style.width;
        inputEl.style.width = "";
      }

      const steppers = document.createElement("span");
      steppers.className = "ui-number-steppers";

      const upBtn = document.createElement("button");
      upBtn.type = "button";
      upBtn.tabIndex = -1;
      upBtn.className = "ui-number-btn";
      upBtn.setAttribute("aria-label", "Increase");
      upBtn.innerHTML = upChevronSVG;
      upBtn.disabled = !!inputEl.disabled;

      const downBtn = document.createElement("button");
      downBtn.type = "button";
      downBtn.tabIndex = -1;
      downBtn.className = "ui-number-btn";
      downBtn.setAttribute("aria-label", "Decrease");
      downBtn.innerHTML = downChevronSVG;
      downBtn.disabled = !!inputEl.disabled;

      steppers.appendChild(upBtn);
      steppers.appendChild(downBtn);

      inputEl.parentNode.insertBefore(wrap, inputEl);
      wrap.appendChild(inputEl);
      wrap.appendChild(steppers);

      upBtn.addEventListener("click", (e) => {
        e.preventDefault();
        stepNumberInput(inputEl, 1);
      });
      downBtn.addEventListener("click", (e) => {
        e.preventDefault();
        stepNumberInput(inputEl, -1);
      });

      const mo = new MutationObserver(() => {
        const dis = !!inputEl.disabled;
        wrap.classList.toggle("is-disabled", dis);
        upBtn.disabled = dis;
        downBtn.disabled = dis;
      });
      mo.observe(inputEl, { attributes: true, attributeFilter: ["disabled"] });
    },
    enhanceAll(root = document) {
      if (!root) return;
      root.querySelectorAll('input[type="number"]').forEach((el) => NumberInput.enhance(el));
    }
  };

  function enhanceAll(root = document) {
    Select.enhanceAll(root);
    NumberInput.enhanceAll(root);
  }

  // --- Modal Component ---
  const Modal = {
    close() {
      closeOpenSelect();
      const bd = $("modal-backdrop");
      if (!bd) return;
      bd.classList.add("hidden");
      bd.innerHTML = "";
    },
    open({ title, iconName = "pencil-simple-fill", bodyHTML, submitLabel = "Save", submitClass = "btn-primary", maxWidth = "", onSubmit }) {
      closeOpenSelect();
      const bd = $("modal-backdrop");
      const widthStyle = maxWidth ? ` style="max-width:${escapeHTML(maxWidth)}"` : "";
      bd.innerHTML = `
        <form id="active-modal-form" class="modal-card"${widthStyle}>
          <div class="modal-head">
            <div class="modal-title">${icon(iconName)} <span>${escapeHTML(title)}</span></div>
          </div>
          ${bodyHTML}
          <div class="modal-foot">
            <button type="button" id="modal-cancel" class="btn">Cancel</button>
            <button type="submit" class="btn ${submitClass}">${escapeHTML(submitLabel)}</button>
          </div>
        </form>`;
      bd.classList.remove("hidden");
      enhanceAll(bd);
      $("modal-cancel").onclick = Modal.close;
      bd.onclick = (e) => { if (e.target === bd) Modal.close(); };
      $("active-modal-form").onsubmit = async (e) => {
        e.preventDefault();
        try {
          await onSubmit();
          Modal.close();
        } catch (err) {
          Toast.show(err.message, "error");
        }
      };
    },
    custom({ title, iconName = "sliders-horizontal-fill", bodyHTML, footHTML = "", maxWidth = "", closable = true }) {
      closeOpenSelect();
      const bd = $("modal-backdrop");
      const widthStyle = maxWidth ? ` style="max-width:${escapeHTML(maxWidth)}"` : "";
      bd.innerHTML = `
        <div class="modal-card"${widthStyle} role="dialog" aria-modal="true">
          <div class="modal-head">
            <div class="modal-title">${icon(iconName)} <span>${escapeHTML(title)}</span></div>
          </div>
          ${bodyHTML}
          ${footHTML ? `<div class="modal-foot">${footHTML}</div>` : ""}
        </div>`;
      bd.classList.remove("hidden");
      enhanceAll(bd);
      bd.onclick = (e) => { if (e.target === bd && closable) Modal.close(); };
      return bd;
    },
    confirm({ title, message, confirmLabel = "Confirm", danger = false, onConfirm }) {
      Modal.open({
        title,
        iconName: danger ? "warning-fill" : "check-circle-fill",
        bodyHTML: `<p class="muted" style="font-size:0.85rem;color:var(--text)">${escapeHTML(message)}</p>`,
        submitLabel: confirmLabel,
        submitClass: danger ? "btn-danger-solid" : "btn-primary",
        onSubmit: onConfirm
      });
    }
  };

  // Global dismissal listeners
  document.addEventListener("click", (e) => {
    if (openSelectState && !openSelectState.wrap.contains(e.target) && !openSelectState.menu.contains(e.target)) {
      closeOpenSelect();
    }
    const rowMenu = $("row-menu");
    if (rowMenu && !rowMenu.contains(e.target) && (!activeMenuAnchor || !activeMenuAnchor.contains(e.target))) {
      Menu.close();
    }
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") {
      if (openSelectState) {
        closeOpenSelect();
        return;
      }
      Menu.close();
      Modal.close();
    }
  });
  window.addEventListener("resize", () => { closeOpenSelect(); Menu.close(); });
  window.addEventListener("scroll", (e) => {
    if (openSelectState && e.target !== openSelectState.menu && !openSelectState.menu.contains(e.target)) {
      closeOpenSelect();
    }
  }, true);

  // --- Button 1s Vertical Slide Success State ---
  const btnFlashState = new WeakMap();
  const Button = {
    flashSuccess(el, label = "Done", durationMs = 1000) {
      if (!el) return;
      const prev = btnFlashState.get(el);
      if (prev) {
        clearTimeout(prev.t1);
        clearTimeout(prev.t2);
      }
      const origHTML = prev ? prev.origHTML : el.innerHTML;
      const origMinW = prev ? prev.origMinW : el.style.minWidth;

      if (!prev) {
        const w = el.offsetWidth;
        if (w > 0) el.style.minWidth = w + "px";
      }

      const isIconOnly = el.classList.contains("btn-icon");
      const successInner = isIconOnly
        ? icon("check-circle-fill", "icon-sm")
        : `${icon("check-circle-fill", "icon-sm")}<span>${escapeHTML(label)}</span>`;

      el.classList.remove("is-btn-success");
      el.innerHTML = `<span class="btn-slide-viewport"><span class="btn-slide-rail"><span class="btn-slide-row">${origHTML}</span><span class="btn-slide-row">${successInner}</span></span></span>`;
      void el.offsetHeight;
      el.classList.add("is-btn-success");

      const entry = { origHTML, origMinW, t1: null, t2: null };
      entry.t1 = setTimeout(() => {
        el.classList.remove("is-btn-success");
        entry.t2 = setTimeout(() => {
          el.innerHTML = origHTML;
          el.style.minWidth = origMinW;
          btnFlashState.delete(el);
        }, 280);
      }, durationMs);
      btnFlashState.set(el, entry);
    }
  };

  window.PisoUI = { icon, escapeHTML, escapeAttr, Toast, Menu, Modal, Select, NumberInput, Button, enhanceAll };
})();
