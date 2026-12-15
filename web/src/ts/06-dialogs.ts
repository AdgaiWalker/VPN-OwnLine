  function supportsTopLayerExit() { try { return typeof CSS !== "undefined" && CSS.supports && CSS.supports("overlay", "auto") && CSS.supports("transition-behavior", "allow-discrete"); } catch (_) { return false; } }
  function closeSheetDialog(dlgOrId) {
    const dlg = typeof dlgOrId === "string" ? (typeof document !== "undefined" ? document.getElementById?.(dlgOrId) : null) : dlgOrId;
    if (!dlg || !(dlg.open || dlg.hasAttribute?.("open"))) return Promise.resolve();
    const finish = () => { dlg.removeAttribute?.("data-closing"); if (typeof dlg.close === "function") { try { if (dlg.open) dlg.close(); } catch (_) {} } else dlg.removeAttribute?.("open"); };
    const reduce = typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches;
    if (reduce || supportsTopLayerExit() || typeof dlg.getAnimations !== "function" || typeof dlg.setAttribute !== "function") { finish(); return Promise.resolve(); }
    if (dlg.hasAttribute("data-closing")) return Promise.resolve();
    dlg.setAttribute("data-closing", ""); let anims = []; try { anims = dlg.getAnimations({ subtree: true }) || []; } catch (_) {}
    if (!anims.length) { finish(); return Promise.resolve(); }
    return Promise.race([Promise.allSettled(anims.map((a) => a?.finished || Promise.resolve())), new Promise((r) => setTimeout(r, 260))]).then(finish);
  }
  var _toastTimer = null;
  function toast(message) {
    if (!message || typeof document === "undefined" || !document.body || typeof document.createElement !== "function") return;
    let wrap = document.getElementById?.("ownline-toast");
    if (!wrap) { wrap = Object.assign(document.createElement("div"), { id: "ownline-toast", className: "ownline-toast" }); wrap.setAttribute("role", "status"); wrap.setAttribute("aria-live", "polite"); wrap.appendChild(Object.assign(document.createElement("span"), { className: "ownline-toast-pill" })); document.body.appendChild(wrap); }
    const inner = wrap.querySelector?.(".ownline-toast-pill") || wrap.firstChild; if (inner) inner.textContent = String(message);
    wrap.classList?.add("is-visible"); if (_toastTimer) clearTimeout(_toastTimer); _toastTimer = setTimeout(() => wrap?.classList?.remove("is-visible"), 2000);
  }
  if (typeof window !== "undefined") Object.assign(window, { ownlineCloseDialog: closeSheetDialog, toast });
  function mountSheet(content: string, resolve: (val: any) => void, initialSel?: string) {
    const prev = document.activeElement, w = Object.assign(document.createElement("dialog"), { className: "sheet", innerHTML: `<div class="sheet-inner">${content}</div>` });
    document.body.appendChild(w); let done = false;
    const close = (val) => {
      if (done) return; done = true; resolve(val);
      let rem = false; const cleanup = () => { if (!rem) { rem = true; if (w.parentNode) w.remove(); } };
      closeSheetDialog(w).then(() => { w.addEventListener?.("transitionend", cleanup, { once: true }); setTimeout(cleanup, 260); });
      if (prev?.isConnected) prev.focus();
    };
    w.addEventListener("cancel", (e) => { e.preventDefault(); close(null); }); w.addEventListener("click", (e) => { if (e.target === w) close(null); });
    w.showModal(); requestAnimationFrame(() => w.querySelector(initialSel || ".sbtn.ok,.sbtn.danger,.sbtn")?.focus());
    (close as any).el = w;
    return close as ((val: any) => void) & { el: HTMLDialogElement };
  }
  function dialog(o: Record<string, any> = {}) {
    return new Promise((res) => {
      const msg = esc(o.message || "").replace(/\n/g, "<br>");
      const close = mountSheet(`<h2>${esc(o.title || "")}</h2>${msg ? `<p>${msg}</p>` : ""}<div class="sheetbtns">${o.cancelText === null ? "" : `<button type="button" class="sbtn cancel">${esc(o.cancelText || "取消")}</button>`}<button type="button" class="sbtn ${o.danger ? "danger" : "ok"}">${esc(o.confirmText || "确定")}</button></div>`, res);
      const a = close.el; a?.querySelector(".sbtn.ok,.sbtn.danger")?.addEventListener("click", () => close(true)); a?.querySelector(".sbtn.cancel")?.addEventListener("click", () => close(false));
    });
  }
  function choose(title, message, actions) {
    return new Promise((res) => {
      const close = mountSheet(`<h2>${esc(title)}</h2>${message ? `<p>${esc(message).replace(/\n/g, "<br>")}</p>` : ""}<div class="sheetbtns">${actions.map((a, i) => `<button type="button" class="sbtn ${a.danger ? "danger" : ""}" data-i="${i}">${esc(a.label)}</button>`).join("")}<button type="button" class="sbtn cancel">取消</button></div>`, res, ".sbtn[data-i]");
      const a = close.el; a?.querySelectorAll(".sbtn[data-i]").forEach((b) => b.addEventListener("click", () => close(parseInt(b.getAttribute("data-i"), 10)))); a?.querySelector(".sbtn.cancel")?.addEventListener("click", () => close(-1));
    });
  }
  function formSheet(title: string, fields: any[], confirmText?: string) {
    return new Promise((res) => {
      const close = mountSheet(`<h2>${esc(title)}</h2>${fields.map((f, i) => `<div class="field"><label for="sf${i}">${esc(f.label)}</label><input id="sf${i}" type="${f.type || "text"}" value="${esc(f.value === undefined ? "" : String(f.value))}" placeholder="${esc(f.ph || "")}"></div>`).join("")}<div class="sheetbtns sheet-actions-spaced"><button type="button" class="sbtn cancel">取消</button><button type="button" class="sbtn ok">${esc(confirmText || "保存")}</button></div>`, res, "#sf0");
      const a = close.el, save = () => close(fields.map((_, i) => ((a?.querySelector("#sf" + i) || document.getElementById("sf" + i)) as any)?.value?.trim() || ""));
      a?.querySelector(".sbtn.ok")?.addEventListener("click", save); a?.querySelector(".sbtn.cancel")?.addEventListener("click", () => close(null));
      a?.addEventListener("keydown", (e) => { if (e.key === "Enter" && e.target.tagName === "INPUT") { e.preventDefault(); save(); } });
    });
  }
