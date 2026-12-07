  function supportsTopLayerExit() {
    try { return typeof CSS !== "undefined" && CSS.supports && CSS.supports("overlay", "auto") && CSS.supports("transition-behavior", "allow-discrete"); } catch (_) { return false; }
  }

  function closeSheetDialog(dlgOrId) {
    const dlg = typeof dlgOrId === "string" ? (typeof document !== "undefined" && document.getElementById ? document.getElementById(dlgOrId) : null) : dlgOrId;
    if (!dlg || !(dlg.open || (dlg.hasAttribute && dlg.hasAttribute("open")))) return Promise.resolve();
    const finish = () => {
      if (dlg.removeAttribute) dlg.removeAttribute("data-closing");
      if (typeof dlg.close === "function") { try { if (dlg.open) dlg.close(); } catch (_) {} }
      else if (dlg.removeAttribute) dlg.removeAttribute("open");
    };
    const reduce = typeof window !== "undefined" && window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduce || supportsTopLayerExit() || typeof dlg.getAnimations !== "function" || typeof dlg.setAttribute !== "function") { finish(); return Promise.resolve(); }
    if (dlg.hasAttribute("data-closing")) return Promise.resolve();
    dlg.setAttribute("data-closing", "");
    let anims = [];
    try { anims = dlg.getAnimations({ subtree: true }) || []; } catch (_) {}
    if (!anims.length) { finish(); return Promise.resolve(); }
    return Promise.race([Promise.allSettled(anims.map((a) => (a && a.finished) || Promise.resolve())), new Promise((r) => setTimeout(r, 260))]).then(finish);
  }
  if (typeof window !== "undefined") window.ownlineCloseDialog = closeSheetDialog;

  var _toastTimer = null;
  function toast(message) {
    if (!message || typeof document === "undefined" || !document.body || typeof document.createElement !== "function") return;
    let wrap = document.getElementById ? document.getElementById("ownline-toast") : null;
    if (!wrap) {
      wrap = document.createElement("div");
      wrap.id = "ownline-toast"; wrap.className = "ownline-toast";
      wrap.setAttribute("role", "status"); wrap.setAttribute("aria-live", "polite");
      const pill = document.createElement("span"); pill.className = "ownline-toast-pill";
      wrap.appendChild(pill); document.body.appendChild(wrap);
    }
    const inner = wrap.querySelector ? wrap.querySelector(".ownline-toast-pill") : wrap.firstChild;
    if (inner) inner.textContent = String(message);
    if (wrap.classList) wrap.classList.add("is-visible");
    if (_toastTimer) clearTimeout(_toastTimer);
    _toastTimer = setTimeout(() => { if (wrap && wrap.classList) wrap.classList.remove("is-visible"); }, 2000);
  }
  if (typeof window !== "undefined") window.toast = toast;

  function mountSheet(content, resolve, initialSelector) {
    const previous = document.activeElement, w = document.createElement("dialog");
    w.className = "sheet"; w.innerHTML = `<div class="sheet-inner">${content}</div>`;
    document.body.appendChild(w);
    let done = false;
    const close = (value) => {
      if (done) return;
      done = true; resolve(value);
      let removed = false;
      const cleanup = () => { if (!removed) { removed = true; if (w.parentNode) w.remove(); } };
      closeSheetDialog(w).then(() => { if (w.addEventListener) w.addEventListener("transitionend", cleanup, { once: true }); setTimeout(cleanup, 260); });
      if (previous && previous.isConnected) previous.focus();
    };
    w.addEventListener("cancel", (e) => { e.preventDefault(); close(null); });
    w.addEventListener("click", (e) => { if (e.target === w) close(null); });
    w.showModal();
    requestAnimationFrame(() => { const first = w.querySelector(initialSelector || ".sbtn.ok,.sbtn.danger,.sbtn"); if (first) first.focus(); });
    return close;
  }

  function dialog(o = {}) {
    return new Promise((resolve) => {
      const msg = esc(o.message || "").replace(/\n/g, "<br>");
      const close = mountSheet(
        `<h2>${esc(o.title || "")}</h2>${msg ? `<p>${msg}</p>` : ""}<div class="sheetbtns">${o.cancelText === null ? "" : `<button type="button" class="sbtn cancel">${esc(o.cancelText || "取消")}</button>`}<button type="button" class="sbtn ${o.danger ? "danger" : "ok"}">${esc(o.confirmText || "确定")}</button></div>`,
        resolve
      );
      const active = document.querySelector("dialog.sheet[open]");
      if (active) {
        const ok = active.querySelector(".sbtn.ok,.sbtn.danger"), cancel = active.querySelector(".sbtn.cancel");
        if (ok) ok.addEventListener("click", () => close(true));
        if (cancel) cancel.addEventListener("click", () => close(false));
      }
    });
  }

  function choose(title, message, actions) {
    return new Promise((resolve) => {
      const close = mountSheet(
        `<h2>${esc(title)}</h2>${message ? `<p>${esc(message).replace(/\n/g, "<br>")}</p>` : ""}<div class="sheetbtns">${actions.map((a, i) => `<button type="button" class="sbtn ${a.danger ? "danger" : ""}" data-i="${i}">${esc(a.label)}</button>`).join("")}<button type="button" class="sbtn cancel">取消</button></div>`,
        resolve, ".sbtn[data-i]"
      );
      const active = document.querySelector("dialog.sheet[open]");
      if (active) {
        active.querySelectorAll(".sbtn[data-i]").forEach((b) => b.addEventListener("click", () => close(parseInt(b.getAttribute("data-i"), 10))));
        const cancel = active.querySelector(".sbtn.cancel");
        if (cancel) cancel.addEventListener("click", () => close(-1));
      }
    });
  }

  function formSheet(title, fields, confirmText) {
    return new Promise((resolve) => {
      const close = mountSheet(
        `<h2>${esc(title)}</h2>${fields.map((f, i) => `<div class="field"><label for="sf${i}">${esc(f.label)}</label><input id="sf${i}" type="${f.type || "text"}" value="${esc(f.value === undefined ? "" : String(f.value))}" placeholder="${esc(f.ph || "")}"></div>`).join("")}<div class="sheetbtns sheet-actions-spaced"><button type="button" class="sbtn cancel">取消</button><button type="button" class="sbtn ok">${esc(confirmText || "保存")}</button></div>`,
        resolve, "#sf0"
      );
      const active = document.querySelector("dialog.sheet[open]");
      const save = () => close(fields.map((_, i) => document.getElementById("sf" + i).value.trim()));
      if (active) {
        const ok = active.querySelector(".sbtn.ok"), cancel = active.querySelector(".sbtn.cancel");
        if (ok) ok.addEventListener("click", save);
        if (cancel) cancel.addEventListener("click", () => close(null));
        active.addEventListener("keydown", (e) => { if (e.key === "Enter" && e.target.tagName === "INPUT") { e.preventDefault(); save(); } });
      }
    });
  }
