  function detectClient() {
    const ua = navigator.userAgent || "", isWx = /MicroMessenger|QQ\//i.test(ua);
    const os = (/iPhone|iPod|iPad/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1)) ? "ios"
      : /Android/.test(ua) ? "android" : /Macintosh|Mac OS X/.test(ua) ? "mac" : /Windows/.test(ua) ? "win" : /Linux/.test(ua) ? "linux" : "other";
    const wxTip = document.getElementById("wx-tip");
    if (wxTip) { wxTip.hidden = !isWx; if (wxTip.style) wxTip.style.display = isWx ? "block" : "none"; }
    if (typeof STATE !== "undefined" && STATE) { STATE.clientOs = os; STATE.isInAppWebview = isWx; }

    const apple = os === "ios" || os === "mac", isIos = os === "ios", flSup = os === "mac" || os === "android" || os === "win" || os === "linux";
    const vis = (id, on, order) => {
      const el = document.getElementById(id); if (!el) return null;
      el.hidden = !on; el.style.display = on ? "" : "none";
      if (order !== undefined) el.style.order = order;
      return el;
    };
    const sr = vis("btn-sr", apple), cl = document.getElementById("btn-clash");
    if (sr) sr.className = isIos ? "btn action-btn apple-client-row primary" : "btn action-btn apple-client-row";
    if (cl) cl.className = isIos ? "btn action-btn apple-client-row" : "btn action-btn apple-client-row primary";
    const pillSr = document.getElementById("pill-sr"), pillCl = document.getElementById("pill-clash");
    if (pillSr) pillSr.className = isIos ? "apple-client-action-pill primary" : "apple-client-action-pill";
    if (pillCl) pillCl.className = isIos ? "apple-client-action-pill" : "apple-client-action-pill primary";
    vis("btn-flclash", flSup);
    if (!apple) vis("apple-store-help", false);
    vis("download-sr", apple); vis("download-flclash", flSup);
    const dc = vis("download-clash", flSup);
    if (dc) dc.href = os === "android" ? "https://github.com/MetaCubeX/ClashMetaForAndroid/releases" : "https://github.com/clash-verge-rev/clash-verge-rev/releases";
    vis("clash-ios-help", isIos);
    vis("client-item-sr", apple, isIos ? "" : "3");
    const itemCl = document.getElementById("client-item-clash"); if (itemCl) itemCl.style.order = isIos ? "" : "1";
    vis("client-item-flclash", flSup, isIos ? "" : "2");

    const zh = typeof isZh === "function" ? isZh() : true;
    const devName = { ios: "iPhone / iPad", mac: "macOS", android: "Android", win: "Windows", linux: "Linux" }[os] || (zh ? "当前设备" : "This Device");
    const devBadge = document.getElementById("client-device-badge"), hubTitle = document.getElementById("hub-device-title");
    if (devBadge) devBadge.textContent = devName;
    if (hubTitle) hubTitle.textContent = zh ? `在 ${devName} 上连接` : `Connect on ${devName}`;
  }

  function _setAssistCards(activeKey) {
    ["sr", "clash", "flclash"].forEach((k) => {
      const el = document.getElementById("assist-" + k), show = Boolean(activeKey && k === activeKey);
      if (el) { el.hidden = !show; el.style.display = show ? "block" : "none"; }
    });
  }

  function openClientHub(activeClientKey) {
    detectClient();
    _setAssistCards(activeClientKey);
    const dlg = document.getElementById("client-hub-dialog");
    if (dlg) { if (typeof dlg.showModal === "function") { if (!dlg.open) dlg.showModal(); } else dlg.setAttribute("open", ""); }
  }
  window.ownlineOpenClientHub = openClientHub;

  function connectPrimary() {
    if (typeof NODES !== "undefined" && Array.isArray(NODES) && NODES.length === 0) {
      if (typeof window !== "undefined" && typeof window.ownlineTriggerActionSetup === "function") window.ownlineTriggerActionSetup("connect");
      else if (typeof window !== "undefined" && typeof window.switchScene === "function") window.switchScene("setup");
      return;
    }
    detectClient();
    const os = (typeof STATE !== "undefined" && STATE && STATE.clientOs) || "other";
    const isWx = Boolean(typeof STATE !== "undefined" && STATE && STATE.isInAppWebview);
    if (!(typeof STATE !== "undefined" && STATE && STATE.importAvailable)) {
      if (typeof window !== "undefined" && typeof window.ownlineOpenOpsWorkspace === "function") window.ownlineOpenOpsWorkspace(true);
      else openClientHub();
      return;
    }
    var targetKey = os === "ios" ? "sr" : "clash";
    const targetBtn = document.getElementById(targetKey === "sr" ? "btn-sr" : "btn-clash");
    const ux = typeof OwnlineUxTracker !== "undefined" ? OwnlineUxTracker : null;
    if (ux) ux.startEpisode("connect_device", { default_attempt: targetKey === "sr" ? "scheme_sr" : "scheme_clash" });
    if (!isWx && targetBtn && targetBtn.href && targetBtn.href !== "#" && typeof targetBtn.onclick === "function") {
      targetBtn.onclick({ preventDefault() {}, _fromPrimary: true });
      let cancelled = false;
      const onHide = () => { if (typeof document !== "undefined" && document.visibilityState === "hidden") cancelled = true; };
      const onBlur = () => { cancelled = true; };
      if (typeof document !== "undefined" && document.addEventListener) document.addEventListener("visibilitychange", onHide, { once: true });
      if (typeof window !== "undefined" && window.addEventListener) window.addEventListener("blur", onBlur, { once: true });
      setTimeout(() => {
        if (typeof document !== "undefined" && document.removeEventListener) document.removeEventListener("visibilitychange", onHide);
        if (typeof window !== "undefined" && window.removeEventListener) window.removeEventListener("blur", onBlur);
        if (!cancelled && (typeof document === "undefined" || document.visibilityState !== "hidden")) {
          if (ux) { ux.recordTrigger("scheme_timeout_hub", "connect_device"); ux.setInfra("scheme_unhandled"); }
          openClientHub(targetKey);
        } else if (ux) ux.finishEpisode("direct_hit");
      }, 1200);
      return;
    }
    openClientHub();
  }
  window.ownlineConnectPrimary = connectPrimary;

  function toggleAppleId() {
    const box = document.getElementById("apple-store-help"); if (!box) return;
    const show = Boolean(box.hidden || (box.style && box.style.display === "none"));
    box.hidden = !show; if (box.style) box.style.display = show ? "block" : "none";
  }
  window.ownlineToggleAppleId = toggleAppleId;

  var _copyHeroTimer = null;
  function flashCopyHeroBtn() {
    const btn = typeof document !== "undefined" && document.getElementById ? document.getElementById("btn-copy-sub") : null;
    if (!btn) return;
    const useEl = typeof btn.querySelector === "function" ? btn.querySelector("use") : null;
    if (btn.classList) btn.classList.add("is-copied");
    if (useEl && useEl.setAttribute) useEl.setAttribute("href", "#i-check");
    if (_copyHeroTimer) clearTimeout(_copyHeroTimer);
    _copyHeroTimer = setTimeout(() => {
      if (btn.classList) btn.classList.remove("is-copied");
      if (useEl && useEl.setAttribute) useEl.setAttribute("href", "#i-copy");
    }, 1600);
  }

  function copyText(value) {
    const note = document.getElementById("copy-note"), zh = typeof isZh === "function" ? isZh() : true;
    const ux = typeof OwnlineUxTracker !== "undefined" ? OwnlineUxTracker : null;
    if (!value) return;
    if (ux) ux.startEpisode("connect_device", { default_attempt: "clipboard_copy" });
    const showManual = (msg) => {
      if (ux) { ux.recordTrigger("clipboard_manual_fallback", "connect_device"); ux.setInfra("clipboard_denied"); ux.finishEpisode("fallback_used"); }
      const code = document.getElementById("suburl"), dlHelp = document.getElementById("download-help"), dlg = document.getElementById("client-hub-dialog");
      if (code) { code.textContent = value; code.onclick = () => copyText(value); }
      if (dlHelp) dlHelp.open = true;
      if (dlg && !dlg.open && typeof dlg.showModal === "function") dlg.showModal();
      if (note) { note.hidden = false; if (note.style) note.style.display = "block"; note.textContent = msg; }
    };
    if (!navigator.clipboard || !navigator.clipboard.writeText) return showManual(zh ? "无法自动复制，请在下方手动选择复制。" : "Auto-copy unavailable; please copy the link manually below.");
    navigator.clipboard.writeText(value).then(() => {
      if (note) { note.hidden = true; if (note.style) note.style.display = "none"; note.textContent = ""; }
      if (ux) ux.finishEpisode("direct_hit");
      flashCopyHeroBtn();
      if (typeof toast === "function") toast(zh ? "已复制订阅链接" : "Subscription link copied");
    }).catch(() => showManual(zh ? "复制失败，请在下方手动选择复制。" : "Copy failed; please copy the link manually below."));
  }

  function wireLinks(importAvailable) {
    if (typeof STATE !== "undefined" && STATE) STATE.importAvailable = Boolean(importAvailable);
    function launchSchemeSafely(uri) {
      if (!uri || uri === "#" || typeof document === "undefined" || typeof document.createElement !== "function" || !document.body || typeof document.body.appendChild !== "function") return;
      try {
        const link = document.createElement("a");
        Object.assign(link, { href: uri, target: "_blank", rel: "noopener noreferrer" });
        link.style.display = "none"; link.setAttribute("aria-hidden", "true");
        document.body.appendChild(link);
        if (typeof link.click === "function") link.click();
        if (link.parentNode && link.parentNode.removeChild) link.parentNode.removeChild(link);
      } catch (_) {}
    }

    const zh = typeof isZh === "function" ? isZh() : true, sub = BASE_SUB_URL, code = document.getElementById("suburl");
    if (!sub) { code.textContent = zh ? "订阅链接暂不可用" : "Subscription link unavailable"; return; }
    code.textContent = sub;
    const title = encodeURIComponent("Evergreen-OwnLine");
    const sr = document.getElementById("btn-sr"), cl = document.getElementById("btn-clash"), fl = document.getElementById("btn-flclash"), srCfg = document.getElementById("btn-sr-config");
    try { sr.href = "shadowrocket://add/sub://" + btoa(sub) + "?title=" + title; } catch (_) { sr.removeAttribute("href"); }
    if (srCfg) {
      srCfg.href = "shadowrocket://config/add/" + encodeURIComponent(sub.replace(/\/+$/, "") + "/shadowrocket");
      if (srCfg.setAttribute) srCfg.setAttribute("aria-disabled", String(!importAvailable));
      srCfg.onclick = (e) => {
        if (e && e.preventDefault) e.preventDefault();
        if (!importAvailable) return;
        launchSchemeSafely(srCfg.href);
        const note = document.getElementById("import-note");
        if (note) note.textContent = zh ? "正在导入防泄漏规则。请在 Shadowrocket「配置」页点击「使用配置」，并保持全局路由为「配置」。" : "Importing anti-leak rules. Tap Use Config in Shadowrocket Config tab and keep Global Routing set to Config.";
      };
    }
    cl.href = "clash://install-config?url=" + encodeURIComponent(sub + "/clash") + "&name=" + title;
    fl.href = "flclash://install-config?url=" + encodeURIComponent(sub + "/clash");

    [{ btn: sr, key: "sr" }, { btn: cl, key: "clash" }, { btn: fl, key: "flclash" }].forEach(({ btn, key }) => {
      if (!btn) return;
      btn.setAttribute("aria-disabled", String(!importAvailable));
      btn.onclick = (e) => {
        if (e && e.preventDefault) e.preventDefault();
        if (!importAvailable) return;
        if (!(e && e._fromPrimary) && typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) {
          OwnlineUxTracker.recordTrigger("alt_client_selected", "connect_device");
          OwnlineUxTracker.finishEpisode("fallback_used");
        }
        launchSchemeSafely(btn.href);
        const note = document.getElementById("import-note");
        if (note) note.textContent = zh ? "正在尝试打开客户端。若未自动拉起，请先下载客户端或手动复制链接导入。" : "Attempting to launch client. If it doesn't open automatically, please download the client or copy the link manually.";
        ["sr", "clash", "flclash"].forEach((k) => { const el = document.getElementById("assist-" + k), s = k === key; if (el) { el.hidden = !s; el.style.display = s ? "block" : "none"; } });
      };
    });
    const hasAny = Boolean(typeof NODES !== "undefined" && Array.isArray(NODES) && NODES.length > 0);
    document.getElementById("import-note").textContent = (importAvailable || !hasAny) ? "" : (zh ? "当前暂无已确认可用的在线节点，您可以先复制订阅链接备用。" : "No verified online nodes available yet. You may copy the subscription link for future use.");
    const btnCopySub = document.getElementById("btn-copy-sub");
    if (btnCopySub) btnCopySub.onclick = () => {
      if (typeof NODES !== "undefined" && Array.isArray(NODES) && NODES.length === 0 && typeof window !== "undefined" && typeof window.ownlineTriggerActionSetup === "function") return window.ownlineTriggerActionSetup("copy");
      copyText(sub);
    };
    const btnManual = document.getElementById("btn-copy-sub-manual"), btnClash = document.getElementById("btn-copy-clash");
    if (btnManual) btnManual.onclick = () => copyText(sub);
    if (btnClash) btnClash.onclick = () => copyText(sub + "/clash");
    code.onclick = () => copyText(sub);
  }
