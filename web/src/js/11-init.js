  function initDialogLightDismiss() {
    if (typeof document === "undefined" || typeof document.querySelectorAll !== "function") return;
    const hasNative = typeof HTMLDialogElement !== "undefined" && ("closedBy" in HTMLDialogElement.prototype);
    const outside = (e, dlg) => { const r = dlg.getBoundingClientRect(); return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom; };
    const closeAnim = (dlg) => { if (typeof window !== "undefined" && window.ownlineCloseDialog) window.ownlineCloseDialog(dlg); else if (dlg && dlg.close) dlg.close(); };
    document.querySelectorAll('dialog[closedby="any"]').forEach((dlg) => {
      if (!hasNative) {
        let downOut = false;
        dlg.addEventListener("pointerdown", (e) => { downOut = outside(e, dlg); });
        dlg.addEventListener("pointerup", (e) => { if (downOut && outside(e, dlg)) closeAnim(dlg); });
      }
      if (dlg.id !== "backup-dialog") {
        dlg.addEventListener("cancel", (e) => {
          if (typeof supportsTopLayerExit === "function" && supportsTopLayerExit()) return;
          if (e && e.preventDefault) e.preventDefault();
          closeAnim(dlg);
        });
      }
    });
  }

  function installClientErrorBuffer() {
    if (typeof window === "undefined") return;
    window.__ownlineClientErrors = window.__ownlineClientErrors || [];
    const pushErr = (kind, msg) => {
      const text = typeof redactLog === "function" ? redactLog(msg) : String(msg || "");
      window.__ownlineClientErrors.push({ ts: new Date().toISOString(), kind, msg: text.slice(0, 240) });
      if (window.__ownlineClientErrors.length > 20) window.__ownlineClientErrors.shift();
    };
    window.addEventListener("error", (e) => pushErr("error", (e && (e.message || (e.error && e.error.message))) || "Script error"));
    window.addEventListener("unhandledrejection", (e) => { const r = e && e.reason; pushErr("rejection", (r && r.message) ? r.message : String(r || "Unhandled rejection")); });
  }

  function initNonSecretDrafts() {
    if (typeof sessionStorage === "undefined") return;
    [["other-ip", "ownline_draft_other_ip"], ["custom-domain-input", "ownline_draft_domain"]].forEach(([id, key]) => {
      const el = document.getElementById(id); if (!el) return;
      try {
        const saved = sessionStorage.getItem(key);
        if (saved && !el.value) el.value = saved;
        el.addEventListener("input", () => { try { sessionStorage.setItem(key, el.value); } catch (_) {} });
      } catch (_) {}
    });
  }

  function initExclusiveAccordions() {
    if ((typeof HTMLDetailsElement !== "undefined" && Object.hasOwn(HTMLDetailsElement.prototype, "name")) || typeof document === "undefined" || !document.addEventListener) return;
    document.addEventListener("toggle", (e) => {
      const d = e && e.target;
      if (!d || d.tagName !== "DETAILS" || !d.open || !d.getAttribute) return;
      const g = d.getAttribute("name");
      if (g) document.querySelectorAll(`details[name="${g.replace(/"/g, '\\"')}"]`).forEach((o) => { if (o !== d) o.open = false; });
    }, true);
  }

  function init() {
    installClientErrorBuffer(); initDialogLightDismiss(); initExclusiveAccordions();
    if (typeof initSecretToggles === "function") initSecretToggles(document);
    if (typeof initAccessibleValidation === "function") initAccessibleValidation(document);
    if (typeof OwnlineInputPin !== "undefined" && OwnlineInputPin && OwnlineInputPin.init) OwnlineInputPin.init(document);
    if (typeof OwnlineImeGuard !== "undefined" && OwnlineImeGuard && OwnlineImeGuard.init) OwnlineImeGuard.init(document);
    if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker && OwnlineUxTracker.initWatchers) OwnlineUxTracker.initWatchers(document);
    applyLanguage(); initNonSecretDrafts(); fetchUserInfo(); setupInputHighlights();
    initSceneRouter(); initCloudParallelSwitch(); initReverseJoin(); setupAiPrompt();
    initInstallCopy(); initOtherConnection(); initInstallProgress(); detectClient();
    initTencentPanel(); initLogFilters(); initQuotaSettings();
    if (typeof window.ownlineInitQuotaPopover === "function") window.ownlineInitQuotaPopover();
    initBackup();
    if (typeof window.initUpdater === "function") window.initUpdater();
    if (typeof window.initLocalPing === "function") window.initLocalPing();
    refreshState(); fetchLogs();
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
