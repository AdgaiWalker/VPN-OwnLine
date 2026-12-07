function _perfNow() {
  return (typeof performance !== "undefined" && performance && typeof performance.now === "function") ? performance.now() : Date.now();
}

function _detectPlatform() {
  const ua = (typeof navigator !== "undefined" && navigator && navigator.userAgent) ? String(navigator.userAgent) : "";
  const touch = (typeof navigator !== "undefined" && navigator && navigator.maxTouchPoints) ? navigator.maxTouchPoints : 0;
  if (/MicroMessenger|QQ\//i.test(ua)) return "webview";
  if (/iPhone|iPod|iPad/i.test(ua) || (/Macintosh/i.test(ua) && touch > 1)) return "ios";
  if (/Android/i.test(ua)) return "android";
  if (/Macintosh|Mac OS X/i.test(ua)) return "macos";
  if (/Windows/i.test(ua)) return "windows";
  return /Linux/i.test(ua) ? "linux" : "unknown";
}

function hasSSHPrivateKeyHeader(text) {
  return /-----BEGIN (?:[A-Z]+ )?PRIVATE KEY-----/.test(text);
}

function isSSHPrivateKeyEncrypted(text) {
  if (!text || !hasSSHPrivateKeyHeader(text)) return false;
  if (/ENCRYPTED/i.test(text)) return true;
  if (/-----BEGIN OPENSSH PRIVATE KEY-----/.test(text)) {
    const body = String(text).replace(/-----BEGIN OPENSSH PRIVATE KEY-----/, "").replace(/-----END OPENSSH PRIVATE KEY-----[\s\S]*$/, "").replace(/\s+/g, "");
    return body.length > 0 && body.indexOf("b3BlbnNzaC1rZXktdjEAAAAABG5vbmU") !== 0;
  }
  return false;
}

function parseSSHAddressSpec(raw) {
  let s = String(raw || "").trim();
  if (!s) return { host: "", username: "root", port: 22, explicitUser: false, explicitPort: false, validPort: true, normalized: "" };
  s = s.replace(/^ssh\s+/i, "");
  let explicitPort = false, portNum = 22, validPort = true, explicitUser = false, username = "root", isBracketedIpv6 = false;
  const dashPort = s.match(/(?:^|\s)-p\s*(\d+)\b/i);
  if (dashPort) {
    explicitPort = true;
    portNum = Number(dashPort[1]);
    s = s.replace(/(?:^|\s)-p\s*\d+\b/ig, " ").trim();
  }
  s = s.replace(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//, "").replace(/[/?#][\s\S]*$/, "").trim().replace(/：/g, ":").replace(/\s+/g, "");

  const atIdx = s.lastIndexOf("@");
  if (atIdx > 0) {
    const cand = s.slice(0, atIdx);
    if (/^[A-Za-z0-9_.-]{1,32}$/.test(cand)) { username = cand; explicitUser = true; s = s.slice(atIdx + 1); }
  }

  const bracket = s.match(/^\[([^\[\]]+)\](?::([^:]*))?$/);
  if (bracket) {
    s = bracket[1];
    isBracketedIpv6 = s.includes(":");
    if (bracket[2]) {
      explicitPort = true;
      if (/^\d+$/.test(bracket[2])) portNum = Number(bracket[2]);
      else validPort = false;
    }
  } else if ((s.match(/:/g) || []).length === 1) {
    const pm = s.match(/^([^:]+):(\d+)$/);
    if (pm) { s = pm[1]; explicitPort = true; portNum = Number(pm[2]); }
    else if (/:$/.test(s)) { s = s.slice(0, -1); }
    else { s = s.split(":")[0]; explicitPort = true; validPort = false; }
  }
  if (explicitPort && (!Number.isInteger(portNum) || portNum < 1 || portNum > 65535)) validPort = false;

  const validHost = Boolean(s) && s.length <= 253 && !/[\s\x00-\x1f\x7f\\/@]/.test(s) && (/^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?$/.test(s) || /^[0-9a-fA-F:]+$/.test(s));
  const host = validHost ? s : "";
  const normHost = (host && (isBracketedIpv6 || (host.includes(":") && explicitPort && portNum !== 22))) ? ("[" + host + "]") : host;
  const normalized = host ? ((explicitUser && username !== "root" ? username + "@" : "") + normHost + (explicitPort && validPort && portNum !== 22 ? ":" + portNum : "")) : "";
  return { host, username, port: portNum, explicitUser, explicitPort, validPort, normalized };
}

function bindSSHKeyPaste(input, onKeyChange) {
  input.addEventListener("paste", (event) => {
    const text = event.clipboardData && event.clipboardData.getData("text/plain");
    if (!text || !hasSSHPrivateKeyHeader(text)) return;
    event.preventDefault();
    input.value = "";
    onKeyChange(text);
  });
  input.addEventListener("input", () => onKeyChange(""));
}

async function copySetupText(text) {
  try { await navigator.clipboard.writeText(text); return true; } catch (_) {
    const input = document.createElement("textarea");
    input.value = text;
    input.style.position = "fixed";
    input.style.opacity = "0";
    document.body.appendChild(input);
    try { input.select(); return document.execCommand("copy"); } catch (_) { return false; } finally { input.remove(); }
  }
}

function _setSecretToggleState(btn, visible) {
  const zh = typeof isZh === "function" ? isZh() : true;
  btn.setAttribute("aria-pressed", String(visible));
  btn.setAttribute("aria-label", zh ? (visible ? "隐藏密码" : "显示密码") : (visible ? "Hide password" : "Show password"));
  const useEl = typeof btn.querySelector === "function" ? btn.querySelector("use") : null;
  if (useEl && typeof useEl.setAttribute === "function") useEl.setAttribute("href", visible ? "#i-eye-off" : "#i-eye");
}

function initSecretToggles(root) {
  if (!root || typeof root.querySelectorAll !== "function") return;
  const doc = typeof document !== "undefined" ? document : root;
  root.querySelectorAll("[data-toggle-secret]").forEach((btn) => {
    btn.addEventListener("click", () => {
      const id = btn.getAttribute("data-toggle-secret");
      const input = id && typeof doc.getElementById === "function" ? doc.getElementById(id) : null;
      if (!input) return;
      const show = input.type === "password";
      input.type = show ? "text" : "password";
      _setSecretToggleState(btn, show);
    });
  });
}

function resetSecretToggles(root) {
  if (!root || typeof root.querySelectorAll !== "function") return;
  const doc = typeof document !== "undefined" ? document : root;
  root.querySelectorAll("[data-toggle-secret]").forEach((btn) => {
    const id = btn.getAttribute("data-toggle-secret");
    const input = id && typeof doc.getElementById === "function" ? doc.getElementById(id) : null;
    if (input && input.type === "text") input.type = "password";
    _setSecretToggleState(btn, false);
  });
}

function initAccessibleValidation(root) {
  if (!root || typeof root.querySelectorAll !== "function" || typeof root.addEventListener !== "function") return;
  const flagged = typeof WeakSet !== "undefined" ? new WeakSet() : null;
  const syncAria = (el) => {
    if (!el || typeof el.matches !== "function" || !el.matches("input, select, textarea")) return;
    let invalid = false;
    try { invalid = el.matches(":user-invalid"); } catch (_) { return; }
    if (invalid) { el.setAttribute("aria-invalid", "true"); if (flagged) flagged.add(el); }
    else if ((flagged && flagged.has(el)) || el.getAttribute("aria-invalid") !== "true") { el.setAttribute("aria-invalid", "false"); if (flagged) flagged.delete(el); }
  };
  root.querySelectorAll("input, select, textarea").forEach(syncAria);
  ["blur", "change", "invalid"].forEach((ev) => root.addEventListener(ev, (e) => syncAria(e.target), true));
  root.addEventListener("input", (e) => { if (e.target && typeof e.target.hasAttribute === "function" && e.target.hasAttribute("aria-invalid")) syncAria(e.target); });
  root.addEventListener("reset", (e) => {
    if (e.target && e.target.elements) setTimeout(() => Array.prototype.forEach.call(e.target.elements, syncAria), 0);
  }, true);
}

var OwnlineUxTracker = (() => {
  let _pageBootMs = _perfNow(), _firstActionMs = 0, _clsCumulative = 0, _opsOpenCount = 0, _primaryTouched = false, _active = null, _ring = [];
  const _boundRoots = typeof WeakSet !== "undefined" ? new WeakSet() : null;
  const _detectSurface = () => {
    if (typeof document !== "undefined" && document && typeof document.getElementById === "function") {
      if (document.getElementById("vault-form")) return "local_vault";
      if (document.getElementById("experience-preview")) return "local_setup";
    }
    return "dashboard";
  };
  const _pushUnique = (arr, val, max = 8) => { if (val && !arr.includes(val) && arr.length < max) arr.push(val); };
  const _hasSignal = (ep) => Boolean(ep && (ep.triggers.length || ep.frictions.length || ep.infra_code !== "none" || ep.redline !== "none" || ep.default_attempt !== "none"));
  const _send = (record) => {
    _ring.push(record);
    if (_ring.length > 20) _ring.shift();
    if (typeof window !== "undefined" && window) {
      window.__ownlineUxEpisodes = _ring.slice();
      if (typeof window.__ownlineTelemetryTransport === "function") { try { window.__ownlineTelemetryTransport(record); } catch (_) {} return; }
    }
    if (typeof window === "undefined" || !window.location || !/^https?:$/.test(String(window.location.protocol || "")) || typeof navigator === "undefined" || !navigator || typeof navigator.sendBeacon !== "function") return;
    try {
      const json = JSON.stringify(record);
      navigator.sendBeacon("/api/ux/episode", typeof Blob === "function" ? new Blob([json], { type: "application/json" }) : json);
    } catch (_) {}
  };

  function startEpisode(episode, opts = {}) {
    if (!_firstActionMs) _firstActionMs = Math.max(1, Math.round(_perfNow() - _pageBootMs));
    if (episode === "connect_device") _primaryTouched = true;
    if (_active && _active.episode === episode) {
      if (opts.default_attempt && _active.default_attempt === "none") _active.default_attempt = opts.default_attempt;
      if (opts.redline) _active.redline = opts.redline;
      return _active;
    }
    if (_active && _hasSignal(_active)) finishEpisode("abandoned");
    const hes = (!_ring.length && _firstActionMs > 0) ? _firstActionMs : 0;
    _active = {
      episode, surface: opts.surface || _detectSurface(), platform: opts.platform || _detectPlatform(),
      default_attempt: opts.default_attempt || "none", triggers: [],
      frictions: hes > 3000 && hes <= 30000 ? ["hesitation_3s"] : [],
      infra_code: "none", redline: opts.redline || "none", startedAt: _perfNow(),
      hesitationMs: hes <= 30000 ? hes : 0, clsStart: _clsCumulative, netMs: 0, netStart: 0, modeSwitches: 0,
    };
    return _active;
  }

  const ensureEpisode = (def, opts) => _active || startEpisode(def || "ops_workspace", opts);
  const recordTrigger = (trig, fb) => _pushUnique(ensureEpisode(fb || "setup_server").triggers, trig);
  const recordFriction = (fric, fb) => _pushUnique(ensureEpisode(fb || "ops_workspace").frictions, fric);
  const noteModeSwitch = () => { const ep = ensureEpisode("setup_server"); if ((ep.modeSwitches = (ep.modeSwitches || 0) + 1) >= 3) _pushUnique(ep.frictions, "mode_thrash"); };
  const setInfra = (code) => { if (_active && code) _active.infra_code = code; };
  const setRedline = (rl) => { ensureEpisode("redline_confirm", { redline: rl }).redline = rl || "none"; };
  const beginNetWait = () => { if (_active && !_active.netStart) _active.netStart = _perfNow(); };
  const endNetWait = (infraCode) => {
    if (!_active) return;
    if (_active.netStart) { _active.netMs += Math.max(0, _perfNow() - _active.netStart); _active.netStart = 0; }
    if (infraCode) _active.infra_code = infraCode;
  };
  const markOpsOpened = () => {
    const sinceBoot = _perfNow() - _pageBootMs;
    _opsOpenCount += 1;
    const ep = startEpisode("ops_workspace");
    if (!_primaryTouched && sinceBoot >= 0 && sinceBoot <= 3000) _pushUnique(ep.frictions, "fast_pierce_ops");
    if (_opsOpenCount >= 2) _pushUnique(ep.frictions, "repeat_manual_toggle");
  };

  function finishEpisode(outcome, opts = {}) {
    if (!_active) { if (!opts.episode) return null; startEpisode(opts.episode, opts); }
    const ep = _active;
    _active = null;
    if (ep.netStart) { ep.netMs += Math.max(0, _perfNow() - ep.netStart); ep.netStart = 0; }
    let finalOutcome = outcome || "completed";
    if (finalOutcome === "direct_hit" && ep.triggers.length > 0) finalOutcome = "recovered";
    const totalMs = Math.max(0, _perfNow() - ep.startedAt);
    const clean = {
      episode: ep.episode, surface: ep.surface, platform: ep.platform, default_attempt: ep.default_attempt,
      triggers: ep.triggers.slice(0, 8), frictions: ep.frictions.slice(0, 8),
      infra_code: opts.infra_code || ep.infra_code || "none", redline: opts.redline || ep.redline || "none",
      outcome: finalOutcome, ui_ms: Math.min(3600000, Math.max(0, Math.round(totalMs - ep.netMs))),
      net_ms: Math.min(600000, Math.max(0, Math.round(ep.netMs))),
      hesitation_ms: Math.min(600000, Math.max(0, Math.round(ep.hesitationMs || 0))),
      cls_milli: Math.min(10000, Math.round(Math.max(0, _clsCumulative - (ep.clsStart || 0)) * 1000)),
    };
    _send(clean);
    return clean;
  }

  function initWatchers(root) {
    const doc = root || (typeof document !== "undefined" ? document : null);
    if (!doc || typeof doc.addEventListener !== "function" || (_boundRoots && _boundRoots.has(doc))) return;
    if (_boundRoots) _boundRoots.add(doc);
    if (typeof PerformanceObserver === "function") {
      try {
        new PerformanceObserver((list) => {
          (list.getEntries ? list.getEntries() : []).forEach((ent) => { if (!ent.hadRecentInput && typeof ent.value === "number") _clsCumulative += ent.value; });
        }).observe({ type: "layout-shift", buffered: true });
      } catch (_) {}
    }
    const clickMap = typeof WeakMap !== "undefined" ? new WeakMap() : null;
    const peekMap = typeof WeakMap !== "undefined" ? new WeakMap() : null;
    const toggleMap = typeof WeakMap !== "undefined" ? new WeakMap() : null;

    doc.addEventListener("click", (e) => {
      const t = e && e.target;
      if (!t || typeof t.closest !== "function") return;
      if (!_firstActionMs) _firstActionMs = Math.max(1, Math.round(_perfNow() - _pageBootMs));
      const container = t.closest("details, dialog, #ops-workspace");
      if (container && peekMap && peekMap.has(container) && !t.closest("summary, .apple-sheet-close, #btn-close-ops")) {
        const st = peekMap.get(container); if (st) st.acted = true;
      }
      const interactive = t.closest("button, a[href], input, select, textarea, summary, label, [role='button'], [tabindex]");
      if ((interactive && (interactive.disabled || (typeof interactive.getAttribute === "function" && interactive.getAttribute("aria-disabled") === "true"))) || (!interactive && t.closest(".tag, .badge, .target-card"))) {
        recordFriction("dead_click");
        return;
      }
      const btn = t.closest("button, [role='button']");
      if (!btn || !clickMap) return;
      const now = _perfNow();
      const times = (clickMap.get(btn) || []).filter((ts) => now - ts <= 1200);
      times.push(now);
      clickMap.set(btn, times.length >= 3 ? (recordFriction("rage_click"), []) : times);
    }, true);

    doc.addEventListener("toggle", (e) => {
      const det = e && e.target;
      if (!det || !peekMap || det.tagName !== "DETAILS") return;
      if (det.open) {
        peekMap.set(det, { openedAt: _perfNow(), acted: false });
        if (toggleMap) { const cnt = (toggleMap.get(det) || 0) + 1; toggleMap.set(det, cnt); if (cnt >= 2) recordFriction("repeat_manual_toggle"); }
      } else if (peekMap.has(det)) {
        const info = peekMap.get(det); peekMap.delete(det);
        if (info && !info.acted && (_perfNow() - info.openedAt) <= 2000) recordFriction("peek_and_bail");
      }
    }, true);

    if (typeof window !== "undefined" && window && typeof window.addEventListener === "function") {
      window.addEventListener("pagehide", () => { if (_active && _hasSignal(_active)) finishEpisode("abandoned"); });
    }
    doc.addEventListener("visibilitychange", () => {
      if (doc.visibilityState === "hidden" && _active && _active.episode !== "connect_device" && _hasSignal(_active)) finishEpisode("abandoned");
    });
  }

  function _resetForTests() {
    _pageBootMs = _perfNow(); _firstActionMs = 0; _clsCumulative = 0; _opsOpenCount = 0; _primaryTouched = false; _active = null; _ring = [];
    if (typeof window !== "undefined" && window) window.__ownlineUxEpisodes = [];
  }

  const api = { startEpisode, recordTrigger, recordFriction, noteModeSwitch, setInfra, setRedline, beginNetWait, endNetWait, markOpsOpened, finishEpisode, initWatchers, getSnapshot: () => _ring.slice(-20), _resetForTests };
  if (typeof window !== "undefined" && window) { window.OwnlineUxTracker = api; window.__ownlineUxEpisodes = _ring; }
  return api;
})();

var OwnlineInputPin = (() => {
  const _boundRoots = typeof WeakSet !== "undefined" ? new WeakSet() : null;
  const _hasAttr = (el) => Boolean(el && typeof el.getAttribute === "function" && typeof el.setAttribute === "function" && typeof el.removeAttribute === "function");
  const markDirty = (el) => { if (!el) return; if (_hasAttr(el)) el.setAttribute("data-user-dirty", "true"); else el.__ownlineUserDirty = true; };
  const clearDirty = (el) => { if (!el) return; if (_hasAttr(el)) el.removeAttribute("data-user-dirty"); else el.__ownlineUserDirty = false; };
  const isDirty = (el) => !el ? false : (_hasAttr(el) ? el.getAttribute("data-user-dirty") === "true" : Boolean(el.__ownlineUserDirty));
  const canSystemWrite = (el, doc) => { const d = doc || (typeof document !== "undefined" ? document : null); return Boolean(el) && !(d && d.activeElement === el) && !isDirty(el); };
  const writeIfClean = (el, value, doc) => canSystemWrite(el, doc) ? ((el.value = value), true) : false;
  function init(root) {
    const doc = root || (typeof document !== "undefined" ? document : null);
    if (!doc || typeof doc.addEventListener !== "function" || (_boundRoots && _boundRoots.has(doc))) return;
    if (_boundRoots) _boundRoots.add(doc);
    const onEdit = (e) => { const t = e && e.target; if (t && t.tagName && /^(INPUT|TEXTAREA|SELECT)$/i.test(String(t.tagName))) markDirty(t); };
    doc.addEventListener("input", onEdit, true);
    doc.addEventListener("change", onEdit, true);
    doc.addEventListener("reset", (e) => { if (e.target && e.target.elements) Array.prototype.forEach.call(e.target.elements, clearDirty); }, true);
  }
  const api = { init, markDirty, clearDirty, isDirty, canSystemWrite, writeIfClean };
  if (typeof window !== "undefined" && window) window.OwnlineInputPin = api;
  return api;
})();

var OwnlineImeGuard = (() => {
  const WINDOW_MS = 500;
  const _boundRoots = typeof WeakSet !== "undefined" ? new WeakSet() : null;
  let _endTs = typeof WeakMap !== "undefined" ? new WeakMap() : null, _lastTarget = null, _lastTs = -1;
  const _isEditable = (el) => Boolean(el && el.tagName && (/^(INPUT|TEXTAREA)$/i.test(String(el.tagName)) || el.isContentEditable));
  const _isEnter = (e) => Boolean(e && (e.key === "Enter" || e.code === "Enter" || e.code === "NumpadEnter" || e.keyCode === 13 || e.which === 13));
  const _setTs = (target, ts) => {
    if (target && typeof target === "object" && _endTs) { if (ts < 0) _endTs.delete(target); else _endTs.set(target, ts); }
    if (ts < 0) { if (!target || target === _lastTarget) _lastTs = -1; } else { _lastTarget = target || null; _lastTs = ts; }
  };
  const _getTs = (target) => (target && typeof target === "object" && _endTs && _endTs.has(target)) ? _endTs.get(target) : ((!target || target === _lastTarget) ? _lastTs : -1);
  const markCompositionEnd = (target) => { const ts = _perfNow(); _setTs(target, ts); return ts; };
  function shouldBlockKeydown(e) {
    if (!e) return false;
    const target = e.target || null;
    if (target && target.tagName && !_isEditable(target)) return false;
    const isEnter = _isEnter(e);
    if (e.isComposing || e.keyCode === 229) {
      if (isEnter || (!e.key && !e.code && e.keyCode === 229)) { _setTs(target, -1); return true; }
      return false;
    }
    if (!isEnter) return false;
    const last = _getTs(target);
    if (last >= 0) { const elapsed = _perfNow() - last; _setTs(target, -1); if (elapsed >= 0 && elapsed < WINDOW_MS) return true; }
    return false;
  }
  function init(root) {
    const doc = root || (typeof document !== "undefined" ? document : null);
    if (!doc || typeof doc.addEventListener !== "function" || (_boundRoots && _boundRoots.has(doc))) return;
    if (_boundRoots) _boundRoots.add(doc);
    doc.addEventListener("compositionstart", (e) => { const t = e && e.target; if (!t || !t.tagName || _isEditable(t)) _setTs(t || null, -1); }, true);
    doc.addEventListener("compositionend", (e) => { const t = e && e.target; if (!t || !t.tagName || _isEditable(t)) markCompositionEnd(t || null); }, true);
    doc.addEventListener("keydown", (e) => {
      if (!shouldBlockKeydown(e)) return;
      if (typeof e.preventDefault === "function") e.preventDefault();
      if (typeof e.stopPropagation === "function") e.stopPropagation();
      if (typeof e.stopImmediatePropagation === "function") e.stopImmediatePropagation();
    }, true);
  }
  const api = { WINDOW_MS, init, markCompositionEnd, getLastCompositionEnd: _getTs, shouldBlockKeydown, _resetForTests: () => { _lastTarget = null; _lastTs = -1; if (typeof WeakMap !== "undefined") _endTs = new WeakMap(); } };
  if (typeof window !== "undefined" && window) window.OwnlineImeGuard = api;
  return api;
})();

var OwnlineScrollPin = (() => {
  const EDGE_TOLERANCE_PX = 40, COOLDOWN_MS = 150;
  let _attached = typeof WeakSet !== "undefined" ? new WeakSet() : null;
  let _lastScrollAt = typeof WeakMap !== "undefined" ? new WeakMap() : null;
  let _lastFallbackEl = null, _lastFallbackAt = -1, _suppress = null;
  const _getTs = (el) => (el && typeof el === "object" && _lastScrollAt && _lastScrollAt.has(el)) ? _lastScrollAt.get(el) : (el === _lastFallbackEl ? _lastFallbackAt : -1);
  const _setTs = (el, ts) => {
    if (el && typeof el === "object" && _lastScrollAt) { if (ts < 0) _lastScrollAt.delete(el); else _lastScrollAt.set(el, ts); }
    if (ts < 0) { if (!el || el === _lastFallbackEl) _lastFallbackAt = -1; } else { _lastFallbackEl = el || null; _lastFallbackAt = ts; }
  };
  function markUserScroll(el) {
    if (!el) return -1;
    if (_suppress && _suppress.el === el && Math.abs((Number(el.scrollTop) || 0) - _suppress.top) < 1 && (_perfNow() - _suppress.at) < 32) return _getTs(el);
    const ts = _perfNow(); _setTs(el, ts); return ts;
  }
  const isInCooldown = (el) => { const ts = _getTs(el); if (ts < 0) return false; const d = _perfNow() - ts; return d >= 0 && d < COOLDOWN_MS; };
  const isNearBottom = (el) => {
    if (!el) return true;
    const sh = Number(el.scrollHeight) || 0, st = Number(el.scrollTop) || 0, ch = Number(el.clientHeight) || 0;
    return sh <= 0 || ch <= 0 || (sh - st - ch) <= EDGE_TOLERANCE_PX;
  };
  const shouldPreserve = (el) => Boolean(el && (isInCooldown(el) || (Number(el.scrollTop) || 0) > 0));
  const _applyTop = (el, nextTop) => { if (!el) return; _suppress = { el, top: nextTop, at: _perfNow() }; el.scrollTop = nextTop; };
  function attach(el) {
    if (!el || typeof el.addEventListener !== "function" || (_attached && _attached.has(el))) return;
    if (_attached) _attached.add(el);
    const onScroll = () => markUserScroll(el);
    ["scroll", "wheel", "touchmove"].forEach((ev) => el.addEventListener(ev, onScroll, { passive: true }));
  }
  function preserve(el, renderFn, opts) {
    if (!el) { if (typeof renderFn === "function") renderFn(); return; }
    attach(el);
    const prevTop = Number(el.scrollTop) || 0, locked = isInCooldown(el), nearBottom = isNearBottom(el);
    if (typeof renderFn === "function") renderFn();
    if (opts && opts.followBottom && !locked && nearBottom && typeof el.scrollHeight === "number") { _applyTop(el, el.scrollHeight); return; }
    if (locked || prevTop > 0) {
      const sh = Number(el.scrollHeight) || 0, ch = Number(el.clientHeight) || 0;
      _applyTop(el, (sh > 0 && ch > 0) ? Math.min(prevTop, Math.max(0, sh - ch)) : prevTop);
    }
  }
  const api = { EDGE_TOLERANCE_PX, COOLDOWN_MS, attach, markUserScroll, isInCooldown, isNearBottom, shouldPreserve, preserve, _resetForTests: () => { _lastFallbackEl = null; _lastFallbackAt = -1; _suppress = null; if (typeof WeakMap !== "undefined") _lastScrollAt = new WeakMap(); if (typeof WeakSet !== "undefined") _attached = new WeakSet(); } };
  if (typeof window !== "undefined" && window) window.OwnlineScrollPin = api;
  return api;
})();

function sanitizeAiPromptText(rawText, extraSecrets, opts) {
  let text = String(rawText || "");
  if (!text) return "";
  let candidates = Array.isArray(extraSecrets) ? extraSecrets.filter(Boolean).map(String) : [];
  if (typeof document !== "undefined" && document) {
    ["ssh-credential", "ssh-passphrase", "tencent-secret-id", "tencent-secret-key", "other-ip", "other-credential", "other-passphrase", "tc-sid", "tc-skey", "initial-password"].forEach((id) => {
      const el = typeof document.getElementById === "function" ? document.getElementById(id) : null;
      if (el && el.value) candidates.push(String(el.value));
    });
    const hostEl = typeof document.querySelector === "function" ? document.querySelector('input[name="host"]') : null;
    if (hostEl && hostEl.value) candidates.push(String(hostEl.value));
  }
  candidates = candidates.map((s) => s.trim()).filter((s) => s.length >= 4 && s !== "127.0.0.1" && s !== "203.0.113.10").sort((a, b) => b.length - a.length);
  for (const c of candidates) if (text.includes(c)) text = text.split(c).join("[REDACTED_INPUT]");

  text = text
    .replace(/-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----[\s\S]*?-----END (?:[A-Z0-9]+ )?PRIVATE KEY-----/g, "[REDACTED_KEY]")
    .replace(/-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----[\s\S]*/g, "[REDACTED_KEY]")
    .replace(/\bAKID[A-Za-z0-9]{12,}\b/g, "[REDACTED_AKID]")
    .replace(/[a-zA-Z][a-zA-Z0-9+.-]*:\/\/[^\s/@'"]+:[^\s/@'"]+@[^\s'"]*/g, "[REDACTED_URL_CRED]")
    .replace(/\/s\/[A-Za-z0-9_-]{8,}/g, "/s/[REDACTED_TOKEN]")
    .replace(/(^|[^A-Za-z0-9_])(password|passwd|secret_key|private_key|token|密码|口令)(\s*[:=]\s*)([A-Za-z0-9_!@#$%^&*+=./-]{4,})/gi, "$1$2$3[REDACTED]")
    .replace(/\b(?:\d{1,3}\.){3}\d{1,3}\b/g, (ip) => (ip === "127.0.0.1" || ip === "203.0.113.10") ? ip : "[REDACTED_IP]");
  if (opts && opts.ensureGuard && !/(?:请勿|严禁|切勿|禁止|不要|never|do not)[\s\S]{0,60}(?:密码|私钥|密钥|明文|凭据|secret|password|private key)/i.test(text)) {
    text += "\n安全红线：严禁在对话窗口索要、发送或回显任何密码、私钥、SecretKey 或明文凭据。";
  }
  return text;
}

function compileOwnlineAiBrief(kind, opts = {}) {
  const platform = opts.platform || _detectPlatform();
  const surface = opts.surface || (typeof document !== "undefined" && document && typeof document.getElementById === "function" && document.getElementById("experience-preview") ? "local_setup" : "dashboard");
  const stageLabels = {
    missing_host: "缺少服务器公网 IPv4", missing_ip: "缺少服务器公网 IPv4", missing_pwd: "缺少服务器登录凭据",
    firewall: "SSH 连通超时或云防火墙拦截", auth: "SSH 密码或私钥验证未通过",
    tc_subaccount: "缺少或未授权腾讯云只读子账号", cloud_general: "准备云控制台权限与入站端口",
  };
  const portNum = Number(opts.sshPort) || 0;
  const header = `[现场状态：客户端=${platform} · 入口=${surface === "local_setup" ? "本机引导 (8765)" : "管理控制台"} · 卡点=${stageLabels[kind] || stageLabels.cloud_general}${portNum > 0 && portNum !== 22 ? ` · SSH目标端口=${portNum}` : ""}]`;
  const defaultBodies = {
    missing_host: "我准备搭建 OwnLine（Ubuntu 22.04+ 或 Debian 12+，带公网 IPv4）。请先确认我是否已有服务器，并一步步带我在云控制台找到公网 IPv4 地址。",
    missing_ip: "我准备搭建 OwnLine（Ubuntu 22.04+ 或 Debian 12+，带公网 IPv4）。请一步步带我在云控制台找到公网 IPv4 地址，或给出高性价比选购建议。",
    missing_pwd: "我有一台云服务器需要接入 OwnLine，目前缺少 SSH 登录密码或私钥。请一步步带我在云控制台找到「重置实例密码」并生效，由我本人填回本地页面。",
    firewall: "我的云服务器接入 OwnLine 时连通超时。请一步步带我在云控制台「防火墙 / 安全组」添加入站放行规则：SSH 端口（默认 22）、80/TCP、8443/TCP、443/TCP 与 443/UDP。",
    auth: "我的云服务器 SSH 验证未通过。请核对 Ubuntu 默认用户名是否为 ubuntu（或 root），并一步步带我在云控制台重置实例密码。",
    tc_subaccount: "我需要在腾讯云后台创建或授权只读子账号以自动读取服务器实例：请带我在「访问管理 CAM -> 用户 -> 自定义创建」勾选编程访问，仅授予 QcloudLHReadOnlyAccess 与 QcloudCVMReadOnlyAccess，拿到 SecretId 和 SecretKey 后由我本人填回本地页面。",
    cloud_general: "我正在配置 OwnLine 云服务器接入。请根据上述现场卡点，带我完成腾讯云只读子账号（QcloudLHReadOnlyAccess / QcloudCVMReadOnlyAccess）、入站端口（22、80/TCP、8443/TCP、443/TCP、443/UDP）或公网 IP 核查。",
  };
  const body = String(opts.basePrompt || "").trim() || defaultBodies[kind] || defaultBodies.cloud_general;
  const guard = "安全与操控红线：所有密钥与密码仅由我本人在本地页面输入，严禁在对话窗口要求我发送密码、私钥或 SecretKey 明文；若操作受阻请指引我返回本地页面改填或切回手动方式。";
  return sanitizeAiPromptText(`${header}\n${body}\n${guard}`, opts.extraSecrets);
}

if (typeof window !== "undefined" && window) {
  window.sanitizeAiPromptText = sanitizeAiPromptText;
  window.compileOwnlineAiBrief = compileOwnlineAiBrief;
}
