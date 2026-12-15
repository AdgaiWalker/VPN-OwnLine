const _perfNow = () => (typeof performance !== "undefined" && typeof performance?.now === "function") ? performance.now() : Date.now();
function _detectPlatform() {
  const ua = typeof navigator !== "undefined" && navigator?.userAgent ? String(navigator.userAgent) : "", touch = (typeof navigator !== "undefined" && navigator?.maxTouchPoints) || 0;
  return /MicroMessenger|QQ\//i.test(ua) ? "webview" : (/iPhone|iPod|iPad/i.test(ua) || (/Macintosh/i.test(ua) && touch > 1)) ? "ios" : /Android/i.test(ua) ? "android" : /Macintosh|Mac OS X/i.test(ua) ? "macos" : /Windows/i.test(ua) ? "windows" : /Linux/i.test(ua) ? "linux" : "unknown";
}
function hasSSHPrivateKeyHeader(text) { return /-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----/.test(text); }
function isSSHPrivateKeyEncrypted(text) {
  if (!text || !hasSSHPrivateKeyHeader(text)) return false;
  if (/-----BEGIN ENCRYPTED PRIVATE KEY-----/.test(text) || /Proc-Type:\s*4,\s*ENCRYPTED/i.test(text) || /DEK-Info:/i.test(text)) return true;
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
  if (dashPort) { explicitPort = true; portNum = Number(dashPort[1]); s = s.replace(/(?:^|\s)-p\s*\d+\b/ig, " ").trim(); }
  s = s.replace(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//, "").replace(/[/?#][\s\S]*$/, "").trim().replace(/：/g, ":").replace(/\s+/g, "");
  const atIdx = s.lastIndexOf("@");
  if (atIdx > 0) { const cand = s.slice(0, atIdx); if (/^[A-Za-z0-9_.-]{1,32}$/.test(cand)) { username = cand; explicitUser = true; s = s.slice(atIdx + 1); } }
  const bracket = s.match(/^\[([^\[\]]+)\](?::([^:]*))?$/);
  if (bracket) {
    s = bracket[1]; isBracketedIpv6 = s.includes(":");
    if (bracket[2]) { explicitPort = true; if (/^\d+$/.test(bracket[2])) portNum = Number(bracket[2]); else validPort = false; }
  } else if ((s.match(/:/g) || []).length === 1) {
    const pm = s.match(/^([^:]+):(\d+)$/);
    if (pm) { s = pm[1]; explicitPort = true; portNum = Number(pm[2]); }
    else if (/:$/.test(s)) s = s.slice(0, -1); else { s = s.split(":")[0]; explicitPort = true; validPort = false; }
  }
  if (explicitPort && (!Number.isInteger(portNum) || portNum < 1 || portNum > 65535)) validPort = false;
  const host = (Boolean(s) && s.length <= 253 && !/[\s\x00-\x1f\x7f\\/@]/.test(s) && (/^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?$/.test(s) || /^[0-9a-fA-F:]+$/.test(s))) ? s : "";
  const normHost = (host && (isBracketedIpv6 || (host.includes(":") && explicitPort && portNum !== 22))) ? `[${host}]` : host;
  const normalized = host ? ((explicitUser && username !== "root" ? username + "@" : "") + normHost + (explicitPort && validPort && portNum !== 22 ? ":" + portNum : "")) : "";
  return { host, username, port: portNum, explicitUser, explicitPort, validPort, normalized };
}
function _isPrivateIPv4(ip) {
  const p = String(ip || "").split(".").map(Number);
  if (p.length !== 4 || p.some((n) => !Number.isInteger(n) || n < 0 || n > 255)) return false;
  return p[0] === 10 || p[0] === 127 || p[0] === 0 || (p[0] === 172 && p[1] >= 16 && p[1] <= 31) || (p[0] === 192 && p[1] === 168) || (p[0] === 169 && p[1] === 254);
}
function _extractValidIPv4s(text) {
  const out = [];
  for (const m of String(text || "").matchAll(/\b((?:\d{1,3}\.){3}\d{1,3})\b/g)) {
    const octs = m[1].split(".").map(Number);
    if (octs.every((n) => Number.isInteger(n) && n >= 0 && n <= 255)) out.push(m[1]);
  }
  return out;
}
function parseServerBundle(raw) {
  let text = String(raw || "").replace(/\r\n?/g, "\n");
  const trimmed = text.trim();
  const empty = { host: "", username: "", port: 22, explicitPort: false, explicitUser: false, password: "", privateKey: "", normalizedAddress: "", matchedFields: [], isBundle: false };
  if (!trimmed) return empty;
  let privateKey = "";
  const pemMatch = text.match(/-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----[\s\S]*?-----END (?:[A-Z0-9]+ )?PRIVATE KEY-----/);
  if (pemMatch) { privateKey = pemMatch[0].trim(); text = text.replace(pemMatch[0], "\n"); }
  let host = "", username = "", port = 22, explicitPort = false, explicitUser = false, password = "", labeledHost = false;
  let fallbackHost = "";
  const lines = text.split("\n").map((l) => l.trim()).filter(Boolean);
  const maskedRe = /^(?:\*+|•+|●+|未设置|已隐藏|隐藏|无|none|null|n\/a|\(hidden\)|<hidden>)$/i;
  for (const line of lines) {
    if (/^ssh\s+/i.test(line)) {
      const sp = parseSSHAddressSpec(line);
      if (sp.host) {
        if (!host) host = sp.host;
        if (sp.explicitUser && !explicitUser) { username = sp.username; explicitUser = true; }
        if (sp.explicitPort && sp.validPort && !explicitPort) { port = sp.port; explicitPort = true; }
      }
      continue;
    }
    const pwdM = line.match(/^(?:初始密码|登录密码|root\s*密码|服务器密码|密码|口令|password|passwd|pass|pwd)\s*[:：=]\s*(.+)$/i);
    if (pwdM) {
      const cand = pwdM[1].trim().replace(/^["'`]|["'`]$/g, "");
      if (cand && !maskedRe.test(cand) && !password) password = cand;
      continue;
    }
    const userM = line.match(/^(?:用户名|登录用户(?:名)?|账号|账户|系统用户|user(?:name)?|login(?:\s*user)?)\s*[:：=]\s*([A-Za-z0-9_.-]{1,32})\b/i);
    if (userM && !explicitUser) { username = userM[1]; explicitUser = true; continue; }
    const portM = line.match(/^(?:ssh\s*端口|端口号|端口|ssh\s*port|port)\s*[:：=]\s*(\d{1,5})\b/i);
    if (portM && !explicitPort) {
      const pn = Number(portM[1]);
      if (Number.isInteger(pn) && pn >= 1 && pn <= 65535) { port = pn; explicitPort = true; }
      continue;
    }
    if (/(?:内网|私网|局域网|private\s*ip|internal\s*ip|lan\s*ip)/i.test(line)) {
      const ips = _extractValidIPv4s(line);
      if (ips.length && !fallbackHost) fallbackHost = ips[0];
      continue;
    }
    const hostM = line.match(/^(?:公网\s*ip(?:v4)?|外网\s*ip(?:v4)?|服务器(?:地址|ip)?|主机(?:地址|名)?|ip\s*(?:地址|address)?|public\s*ip(?:v4)?|host(?:name)?|server(?:\s*address)?|address)\s*[:：=]\s*(.+)$/i);
    if (hostM) {
      const sp = parseSSHAddressSpec(hostM[1].trim());
      if (sp.host) {
        host = sp.host; labeledHost = true;
        if (sp.explicitUser && !explicitUser) { username = sp.username; explicitUser = true; }
        if (sp.explicitPort && sp.validPort && !explicitPort) { port = sp.port; explicitPort = true; }
      }
      continue;
    }
    const ips = _extractValidIPv4s(line);
    for (const ip of ips) {
      if (!_isPrivateIPv4(ip)) { if (!host) host = ip; }
      else if (!fallbackHost) fallbackHost = ip;
    }
  }
  if (!host && fallbackHost) host = fallbackHost;
  if (!host && lines.length === 1) {
    const sp = parseSSHAddressSpec(lines[0]);
    if (sp.host) {
      host = sp.host;
      if (sp.explicitUser && !explicitUser) { username = sp.username; explicitUser = true; }
      if (sp.explicitPort && sp.validPort && !explicitPort) { port = sp.port; explicitPort = true; }
    }
  }
  const matchedFields = [];
  if (host) matchedFields.push("host");
  if (explicitUser && username) matchedFields.push("username");
  if (explicitPort) matchedFields.push("port");
  if (password) matchedFields.push("password");
  if (privateKey) matchedFields.push("privateKey");
  const normHost = host && host.includes(":") && explicitPort && port !== 22 ? `[${host}]` : host;
  const normalizedAddress = host ? ((explicitUser && username && username !== "root" ? username + "@" : "") + normHost + (explicitPort && port !== 22 ? ":" + port : "")) : "";
  const isBundle = Boolean(host && (labeledHost || matchedFields.length >= 2 || (lines.length >= 2 && (Boolean(password) || Boolean(privateKey) || explicitUser || explicitPort))));
  return { host, username, port, explicitPort, explicitUser, password, privateKey, normalizedAddress, matchedFields, isBundle };
}
const _PW_RAW: any = /* {{PASSWORD_POLICY}} */null;
const _PW_POLICY: { min_length: number; min_variety_under_16: number; weak_prefixes: string[]; blocklist: string[] } = _PW_RAW || { min_length: 12, min_variety_under_16: 2, weak_prefixes: [], blocklist: [] };
const _WEAK_PASSWORD_BLOCKLIST = new Set(_PW_POLICY.blocklist || []);
const _WEAK_PREFIX_RE = new RegExp(`^(?:${(_PW_POLICY.weak_prefixes || []).join("|")})[0-9!@#$%^&*._-]*$`, "i");
function _isMonotonicSequence(s) {
  if (s.length < 6) return false;
  let asc = true, desc = true;
  for (let i = 1; i < s.length; i += 1) {
    const diff = s.charCodeAt(i) - s.charCodeAt(i - 1);
    if (diff !== 1) asc = false;
    if (diff !== -1) desc = false;
  }
  return asc || desc;
}
function validatePasswordStrength(password) {
  const pwd = String(password ?? ""), lower = pwd.toLowerCase(), reasons = [], minLen = _PW_POLICY.min_length || 12, minVar = _PW_POLICY.min_variety_under_16 || 2;
  if (pwd.length < minLen) reasons.push("min_length");
  if (_WEAK_PASSWORD_BLOCKLIST.has(lower) || _WEAK_PREFIX_RE.test(lower)) reasons.push("common_weak_password");
  if (pwd.length > 0 && /^(.)\1+$/.test(pwd)) reasons.push("repeated_chars");
  if (_isMonotonicSequence(lower)) reasons.push("sequential_chars");
  const variety = [/[a-z]/, /[A-Z]/, /[0-9]/, /[^a-zA-Z0-9]/].filter((r) => r.test(pwd)).length;
  if (pwd.length >= minLen && variety < minVar && pwd.length < 16) reasons.push("low_variety");
  if (reasons.length > 0) {
    const msg = reasons.includes("min_length")
      ? "密码长度至少 12 位，建议包含大小写字母与数字。"
      : reasons.includes("common_weak_password") || reasons.includes("repeated_chars") || reasons.includes("sequential_chars")
        ? "请勿使用常见弱口令、重复字符或连续序列，建议混合大小写字母、数字与符号。"
        : "密码字符种类过少，建议同时包含字母与数字或使用至少 16 位口令。";
    return { ok: false, code: "ERR_WEAK_PASSWORD", score: 0, level: "weak", reasons, message: msg };
  }
  const strong = variety >= 3 || pwd.length >= 16;
  const score = (variety >= 3 && pwd.length >= 16) ? 4 : (strong ? 3 : 2);
  return { ok: true, code: "", score, level: strong ? "strong" : "fair", reasons: [], message: "" };
}
function bindSSHKeyPaste(input: any, onKeyChange: (key: string) => void, onBundle?: (bundle: any) => any) {
  input.addEventListener("paste", (e) => {
    const t = e.clipboardData?.getData("text/plain");
    if (!t) return;
    if (typeof onBundle === "function") {
      const b = parseServerBundle(t);
      if (b.isBundle) { e.preventDefault(); onBundle(b); return; }
    }
    if (!hasSSHPrivateKeyHeader(t)) return;
    e.preventDefault(); input.value = ""; onKeyChange(t);
  });
  input.addEventListener("input", () => onKeyChange(""));
}
async function copySetupText(text) {
  try { await navigator.clipboard.writeText(text); return true; } catch (_) {
    const ta = Object.assign(document.createElement("textarea"), { value: text });
    ta.style.cssText = "position:fixed;opacity:0"; document.body.appendChild(ta);
    try { ta.select(); return document.execCommand("copy"); } catch (_) { return false; } finally { ta.remove(); }
  }
}
function _setSecretToggleState(btn, visible) {
  const zh = typeof isZh === "function" ? isZh() : true;
  btn.setAttribute("aria-pressed", String(visible));
  btn.setAttribute("aria-label", zh ? (visible ? "隐藏密码" : "显示密码") : (visible ? "Hide password" : "Show password"));
  const useEl = typeof btn.querySelector === "function" ? btn.querySelector("use") : null;
  if (typeof useEl?.setAttribute === "function") useEl.setAttribute("href", visible ? "#i-eye-off" : "#i-eye");
}
function initSecretToggles(root) {
  if (typeof root?.querySelectorAll !== "function") return;
  const doc = typeof document !== "undefined" ? document : root;
  root.querySelectorAll("[data-toggle-secret]").forEach((btn) => {
    if (typeof btn?.addEventListener !== "function") return;
    btn.addEventListener("click", () => {
      const id = btn.getAttribute("data-toggle-secret"), inp = id && typeof doc?.getElementById === "function" ? doc.getElementById(id) : null;
      if (!inp) return;
      const show = inp.type === "password"; inp.type = show ? "text" : "password"; _setSecretToggleState(btn, show);
    });
  });
}
function resetSecretToggles(root) {
  if (typeof root?.querySelectorAll !== "function") return;
  const doc = typeof document !== "undefined" ? document : root;
  root.querySelectorAll("[data-toggle-secret]").forEach((btn) => {
    const id = btn.getAttribute("data-toggle-secret"), inp = id && typeof doc?.getElementById === "function" ? doc.getElementById(id) : null;
    if (inp && inp.type === "text") inp.type = "password";
    _setSecretToggleState(btn, false);
  });
}
function initAccessibleValidation(root) {
  if (typeof root?.querySelectorAll !== "function" || typeof root?.addEventListener !== "function") return;
  const flagged = typeof WeakSet !== "undefined" ? new WeakSet() : null;
  const syncAria = (el) => {
    if (typeof el?.matches !== "function" || !el.matches("input, select, textarea")) return;
    let inv = false; try { inv = el.matches(":user-invalid"); } catch (_) { return; }
    if (inv) { el.setAttribute("aria-invalid", "true"); flagged?.add(el); }
    else if (flagged?.has(el) || el.getAttribute("aria-invalid") !== "true") { el.setAttribute("aria-invalid", "false"); flagged?.delete(el); }
  };
  root.querySelectorAll("input, select, textarea").forEach(syncAria);
  ["blur", "change", "invalid"].forEach((ev) => root.addEventListener(ev, (e) => syncAria(e.target), true));
  root.addEventListener("input", (e) => { if (typeof e.target?.hasAttribute === "function" && e.target.hasAttribute("aria-invalid")) syncAria(e.target); });
  root.addEventListener("reset", (e) => { if (e.target?.elements) setTimeout(() => Array.prototype.forEach.call(e.target.elements, syncAria), 0); }, true);
}
var OwnlineUxTracker = (() => {
  let _boot = _perfNow(), _first = 0, _cls = 0, _ops = 0, _pri = false, _act = null, _ring = [];
  const _roots = typeof WeakSet !== "undefined" ? new WeakSet() : null;
  const _surf = () => (typeof document !== "undefined" && typeof document.getElementById === "function") ? (document.getElementById("vault-form") ? "local_vault" : document.getElementById("experience-preview") ? "local_setup" : "dashboard") : "dashboard";
  const _push = (a, v) => { if (v && !a.includes(v) && a.length < 8) a.push(v); };
  const _sig = (e) => Boolean(e && (e.triggers.length || e.frictions.length || e.infra_code !== "none" || e.redline !== "none" || e.default_attempt !== "none"));
  const _send = (rec) => {
    _ring.push(rec); if (_ring.length > 20) _ring.shift();
    if (typeof window !== "undefined" && window) { window.__ownlineUxEpisodes = _ring.slice(); if (typeof window.__ownlineTelemetryTransport === "function") { try { window.__ownlineTelemetryTransport(rec); } catch (_) {} return; } }
    if (typeof window === "undefined" || !/^https?:$/.test(String(window.location?.protocol || "")) || typeof navigator === "undefined" || typeof navigator?.sendBeacon !== "function") return;
    try { const j = JSON.stringify(rec); navigator.sendBeacon("/api/ux/episode", typeof Blob === "function" ? new Blob([j], { type: "application/json" }) : j); } catch (_) {}
  };
  function startEpisode(episode: string, opts: Record<string, any> = {}) {
    if (!_first) _first = Math.max(1, Math.round(_perfNow() - _boot));
    if (episode === "connect_device") _pri = true;
    if (_act && _act.episode === episode) { if (opts.default_attempt && _act.default_attempt === "none") _act.default_attempt = opts.default_attempt; if (opts.redline) _act.redline = opts.redline; return _act; }
    if (_act && _sig(_act)) finishEpisode("abandoned");
    const hes = (!_ring.length && _first > 0) ? _first : 0;
    return (_act = { episode, surface: opts.surface || _surf(), platform: opts.platform || _detectPlatform(), default_attempt: opts.default_attempt || "none", triggers: [], frictions: hes > 3000 && hes <= 30000 ? ["hesitation_3s"] : [], infra_code: "none", redline: opts.redline || "none", startedAt: _perfNow(), hesitationMs: hes <= 30000 ? hes : 0, clsStart: _cls, netMs: 0, netStart: 0, modeSwitches: 0 });
  }
  const ensure = (d?: string, o?: Record<string, any>) => _act || startEpisode(d || "ops_workspace", o);
  const recordTrigger = (t: string, fb?: string) => _push(ensure(fb || "setup_server").triggers, t);
  const recordFriction = (f: string, fb?: string) => _push(ensure(fb || "ops_workspace").frictions, f);
  const noteModeSwitch = () => { const e = ensure("setup_server"); if ((e.modeSwitches = (e.modeSwitches || 0) + 1) >= 3) _push(e.frictions, "mode_thrash"); };
  const setInfra = (c) => { if (_act && c) _act.infra_code = c; };
  const setRedline = (r) => { ensure("redline_confirm", { redline: r }).redline = r || "none"; };
  const beginNetWait = () => { if (_act && !_act.netStart) _act.netStart = _perfNow(); };
  const endNetWait = (c?: string) => { if (!_act) return; if (_act.netStart) { _act.netMs += Math.max(0, _perfNow() - _act.netStart); _act.netStart = 0; } if (c) _act.infra_code = c; };
  const markOpsOpened = () => { const dt = _perfNow() - _boot; _ops += 1; const e = startEpisode("ops_workspace"); if (!_pri && dt >= 0 && dt <= 3000) _push(e.frictions, "fast_pierce_ops"); if (_ops >= 2) _push(e.frictions, "repeat_manual_toggle"); };
  function finishEpisode(outcome?: string, opts: Record<string, any> = {}) {
    if (!_act) { if (!opts.episode) return null; startEpisode(opts.episode, opts); }
    const e = _act; _act = null; if (e.netStart) { e.netMs += Math.max(0, _perfNow() - e.netStart); e.netStart = 0; }
    let out = outcome || "completed"; if (out === "direct_hit" && e.triggers.length > 0) out = "recovered";
    const clean = { episode: e.episode, surface: e.surface, platform: e.platform, default_attempt: e.default_attempt, triggers: e.triggers.slice(0, 8), frictions: e.frictions.slice(0, 8), infra_code: opts.infra_code || e.infra_code || "none", redline: opts.redline || e.redline || "none", outcome: out, ui_ms: Math.min(3600000, Math.max(0, Math.round(Math.max(0, _perfNow() - e.startedAt) - e.netMs))), net_ms: Math.min(600000, Math.max(0, Math.round(e.netMs))), hesitation_ms: Math.min(600000, Math.max(0, Math.round(e.hesitationMs || 0))), cls_milli: Math.min(10000, Math.round(Math.max(0, _cls - (e.clsStart || 0)) * 1000)) };
    _send(clean); return clean;
  }
  function initWatchers(root) {
    const doc = root || (typeof document !== "undefined" ? document : null);
    if (typeof doc?.addEventListener !== "function" || _roots?.has(doc)) return;
    _roots?.add(doc);
    if (typeof PerformanceObserver === "function") try { new PerformanceObserver((l) => (l.getEntries?.() || []).forEach((en) => { if (!en.hadRecentInput && typeof en.value === "number") _cls += en.value; })).observe({ type: "layout-shift", buffered: true }); } catch (_) {}
    const cm = typeof WeakMap !== "undefined" ? new WeakMap() : null, pm = typeof WeakMap !== "undefined" ? new WeakMap() : null, tm = typeof WeakMap !== "undefined" ? new WeakMap() : null;
    doc.addEventListener("click", (e) => {
      const t = e?.target; if (typeof t?.closest !== "function") return;
      if (!_first) _first = Math.max(1, Math.round(_perfNow() - _boot));
      const c = t.closest("details, dialog, #ops-workspace"); if (c && pm?.has(c) && !t.closest("summary, .apple-sheet-close, #btn-close-ops")) { const st = pm.get(c); if (st) st.acted = true; }
      const inter = t.closest("button, a[href], input, select, textarea, summary, label, [role='button'], [tabindex]");
      if ((inter && (inter.disabled || inter.getAttribute?.("aria-disabled") === "true")) || (!inter && t.closest(".tag, .badge, .target-card"))) return recordFriction("dead_click");
      const btn = t.closest("button, [role='button']"); if (!btn || !cm) return;
      const now = _perfNow(), ts = (cm.get(btn) || []).filter((x) => now - x <= 1200); ts.push(now); cm.set(btn, ts.length >= 3 ? (recordFriction("rage_click"), []) : ts);
    }, true);
    doc.addEventListener("toggle", (e) => {
      const d = e?.target; if (!d || !pm || d.tagName !== "DETAILS") return;
      if (d.open) { pm.set(d, { at: _perfNow(), acted: false }); if (tm) { const n = (tm.get(d) || 0) + 1; tm.set(d, n); if (n >= 2) recordFriction("repeat_manual_toggle"); } }
      else if (pm.has(d)) { const i = pm.get(d); pm.delete(d); if (i && !i.acted && (_perfNow() - i.at) <= 2000) recordFriction("peek_and_bail"); }
    }, true);
    if (typeof window !== "undefined" && typeof window?.addEventListener === "function") window.addEventListener("pagehide", () => { if (_act && _sig(_act)) finishEpisode("abandoned"); });
    doc.addEventListener("visibilitychange", () => { if (doc.visibilityState === "hidden" && _act && _act.episode !== "connect_device" && _sig(_act)) finishEpisode("abandoned"); });
  }
  const _resetForTests = () => { _boot = _perfNow(); _first = _cls = _ops = 0; _pri = false; _act = null; _ring = []; if (typeof window !== "undefined" && window) window.__ownlineUxEpisodes = []; };
  const api = { startEpisode, recordTrigger, recordFriction, noteModeSwitch, setInfra, setRedline, beginNetWait, endNetWait, markOpsOpened, finishEpisode, initWatchers, getSnapshot: () => _ring.slice(-20), _resetForTests };
  if (typeof window !== "undefined" && window) { window.OwnlineUxTracker = api; window.__ownlineUxEpisodes = _ring; }
  return api;
})();
var OwnlineInputPin = (() => {
  const _roots = typeof WeakSet !== "undefined" ? new WeakSet() : null, _attr = (el) => Boolean(el && typeof el.getAttribute === "function" && typeof el.setAttribute === "function" && typeof el.removeAttribute === "function");
  const markDirty = (el) => { if (!el) return; if (_attr(el)) el.setAttribute("data-user-dirty", "true"); else el.__ownlineUserDirty = true; };
  const clearDirty = (el) => { if (!el) return; if (_attr(el)) el.removeAttribute("data-user-dirty"); else el.__ownlineUserDirty = false; };
  const isDirty = (el) => !el ? false : (_attr(el) ? el.getAttribute("data-user-dirty") === "true" : Boolean(el.__ownlineUserDirty));
  const canSystemWrite = (el: any, doc?: any) => { const d = doc || (typeof document !== "undefined" ? document : null); return Boolean(el) && !(d && d.activeElement === el) && !isDirty(el); };
  const writeIfClean = (el, v, doc) => canSystemWrite(el, doc) ? ((el.value = v), true) : false;
  function init(root) {
    const doc = root || (typeof document !== "undefined" ? document : null);
    if (typeof doc?.addEventListener !== "function" || _roots?.has(doc)) return;
    _roots?.add(doc);
    const onE = (e) => { const t = e?.target; if (t?.tagName && /^(INPUT|TEXTAREA|SELECT)$/i.test(String(t.tagName))) markDirty(t); };
    doc.addEventListener("input", onE, true); doc.addEventListener("change", onE, true);
    doc.addEventListener("reset", (e) => { if (e.target?.elements) Array.prototype.forEach.call(e.target.elements, clearDirty); }, true);
  }
  const api = { init, markDirty, clearDirty, isDirty, canSystemWrite, writeIfClean };
  if (typeof window !== "undefined" && window) window.OwnlineInputPin = api;
  return api;
})();
var OwnlineImeGuard = (() => {
  const WINDOW_MS = 500, _roots = typeof WeakSet !== "undefined" ? new WeakSet() : null;
  let _end = typeof WeakMap !== "undefined" ? new WeakMap() : null, _lt = null, _ts = -1;
  const _ed = (el) => Boolean(el?.tagName && (/^(INPUT|TEXTAREA)$/i.test(String(el.tagName)) || el.isContentEditable));
  const _ent = (e) => Boolean(e && (e.key === "Enter" || e.code === "Enter" || e.code === "NumpadEnter" || e.keyCode === 13 || e.which === 13));
  const _set = (t, ts) => { if (t && typeof t === "object" && _end) { if (ts < 0) _end.delete(t); else _end.set(t, ts); } if (ts < 0) { if (!t || t === _lt) _ts = -1; } else { _lt = t || null; _ts = ts; } };
  const _get = (t) => (t && typeof t === "object" && _end?.has(t)) ? _end.get(t) : ((!t || t === _lt) ? _ts : -1);
  const markCompositionEnd = (t) => { const ts = _perfNow(); _set(t, ts); return ts; };
  function shouldBlockKeydown(e) {
    if (!e) return false;
    const t = e.target || null; if (t?.tagName && !_ed(t)) return false;
    const isE = _ent(e);
    if (e.isComposing || e.keyCode === 229) { if (isE || (!e.key && !e.code && e.keyCode === 229)) { _set(t, -1); return true; } return false; }
    if (!isE) return false;
    const last = _get(t);
    if (last >= 0) { const el = _perfNow() - last; _set(t, -1); if (el >= 0 && el < WINDOW_MS) return true; }
    return false;
  }
  function init(root) {
    const doc = root || (typeof document !== "undefined" ? document : null);
    if (typeof doc?.addEventListener !== "function" || _roots?.has(doc)) return;
    _roots?.add(doc);
    doc.addEventListener("compositionstart", (e) => { const t = e?.target; if (!t?.tagName || _ed(t)) _set(t || null, -1); }, true);
    doc.addEventListener("compositionend", (e) => { const t = e?.target; if (!t?.tagName || _ed(t)) markCompositionEnd(t || null); }, true);
    doc.addEventListener("keydown", (e) => { if (!shouldBlockKeydown(e)) return; e.preventDefault?.(); e.stopPropagation?.(); e.stopImmediatePropagation?.(); }, true);
  }
  const api = { WINDOW_MS, init, markCompositionEnd, getLastCompositionEnd: _get, shouldBlockKeydown, _resetForTests: () => { _lt = null; _ts = -1; if (typeof WeakMap !== "undefined") _end = new WeakMap(); } };
  if (typeof window !== "undefined" && window) window.OwnlineImeGuard = api;
  return api;
})();
var OwnlineScrollPin = (() => {
  const EDGE_TOLERANCE_PX = 40, COOLDOWN_MS = 150;
  let _att = typeof WeakSet !== "undefined" ? new WeakSet() : null, _at = typeof WeakMap !== "undefined" ? new WeakMap() : null, _le = null, _la = -1, _sup = null;
  const _get = (el) => (el && typeof el === "object" && _at?.has(el)) ? _at.get(el) : (el === _le ? _la : -1);
  const _set = (el, ts) => { if (el && typeof el === "object" && _at) { if (ts < 0) _at.delete(el); else _at.set(el, ts); } if (ts < 0) { if (!el || el === _le) _la = -1; } else { _le = el || null; _la = ts; } };
  function markUserScroll(el) { if (!el) return -1; if (_sup?.el === el && Math.abs((Number(el.scrollTop) || 0) - _sup.top) < 1 && (_perfNow() - _sup.at) < 32) return _get(el); const ts = _perfNow(); _set(el, ts); return ts; }
  const isInCooldown = (el) => { const ts = _get(el); return ts >= 0 && (_perfNow() - ts) >= 0 && (_perfNow() - ts) < COOLDOWN_MS; };
  const isNearBottom = (el) => !el || ((Number(el.scrollHeight) || 0) <= 0 || (Number(el.clientHeight) || 0) <= 0 || ((Number(el.scrollHeight) || 0) - (Number(el.scrollTop) || 0) - (Number(el.clientHeight) || 0)) <= EDGE_TOLERANCE_PX);
  const shouldPreserve = (el) => Boolean(el && (isInCooldown(el) || (Number(el.scrollTop) || 0) > 0));
  const _apply = (el, top) => { if (!el) return; _sup = { el, top, at: _perfNow() }; el.scrollTop = top; };
  function attach(el) { if (typeof el?.addEventListener !== "function" || _att?.has(el)) return; _att?.add(el); const fn = () => markUserScroll(el); ["scroll", "wheel", "touchmove"].forEach((ev) => el.addEventListener(ev, fn, { passive: true })); }
  function preserve(el: any, renderFn: () => void, opts?: Record<string, any>) {
    if (!el) { renderFn?.(); return; }
    attach(el); const prev = Number(el.scrollTop) || 0, locked = isInCooldown(el), near = isNearBottom(el);
    renderFn?.();
    if (opts?.followBottom && !locked && near && typeof el.scrollHeight === "number") return _apply(el, el.scrollHeight);
    if (locked || prev > 0) { const sh = Number(el.scrollHeight) || 0, ch = Number(el.clientHeight) || 0; _apply(el, (sh > 0 && ch > 0) ? Math.min(prev, Math.max(0, sh - ch)) : prev); }
  }
  const api = { EDGE_TOLERANCE_PX, COOLDOWN_MS, attach, markUserScroll, isInCooldown, isNearBottom, shouldPreserve, preserve, _resetForTests: () => { _le = _sup = null; _la = -1; if (typeof WeakMap !== "undefined") _at = new WeakMap(); if (typeof WeakSet !== "undefined") _att = new WeakSet(); } };
  if (typeof window !== "undefined" && window) window.OwnlineScrollPin = api;
  return api;
})();
function sanitizeAiPromptText(rawText: string, extraSecrets?: any, opts?: Record<string, any>): string {
  let text = String(rawText || ""); if (!text) return "";
  let cands = Array.isArray(extraSecrets) ? extraSecrets.filter(Boolean).map(String) : [];
  if (typeof document !== "undefined" && document) {
    ["ssh-credential", "ssh-passphrase", "tencent-secret-id", "tencent-secret-key", "other-ip", "other-credential", "other-passphrase", "tc-sid", "tc-skey", "initial-password"].forEach((id) => { const v = document.getElementById?.(id)?.value; if (v) cands.push(String(v)); });
    const hv = document.querySelector?.('input[name="host"]')?.value; if (hv) cands.push(String(hv));
  }
  cands = cands.map((s) => s.trim()).filter((s) => s.length >= 4 && s !== "127.0.0.1" && s !== "203.0.113.10").sort((a, b) => b.length - a.length);
  for (const c of cands) if (text.includes(c)) text = text.split(c).join("[REDACTED_INPUT]");
  text = text.replace(/-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----[\s\S]*?-----END (?:[A-Z0-9]+ )?PRIVATE KEY-----/g, "[REDACTED_KEY]").replace(/-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----[\s\S]*/g, "[REDACTED_KEY]").replace(/\bAKID[A-Za-z0-9]{12,}\b/g, "[REDACTED_AKID]").replace(/[a-zA-Z][a-zA-Z0-9+.-]*:\/\/[^\s/@'"]+:[^\s/@'"]+@[^\s'"]*/g, "[REDACTED_URL_CRED]").replace(/\/s\/[A-Za-z0-9_-]{8,}/g, "/s/[REDACTED_TOKEN]").replace(/(^|[^A-Za-z0-9_])(password|passwd|secret_key|private_key|token|密码|口令)(\s*[:=]\s*)([A-Za-z0-9_!@#$%^&*+=./-]{4,})/gi, "$1$2$3[REDACTED]").replace(/\b(?:\d{1,3}\.){3}\d{1,3}\b/g, (ip) => (ip === "127.0.0.1" || ip === "203.0.113.10") ? ip : "[REDACTED_IP]");
  if (opts?.ensureGuard && !/(?:请勿|严禁|切勿|禁止|不要|never|do not)[\s\S]{0,60}(?:密码|私钥|密钥|明文|凭据|secret|password|private key)/i.test(text)) text += "\n安全红线：严禁在对话窗口索要、发送或回显任何密码、私钥、SecretKey 或明文凭据。";
  return text;
}
function compileOwnlineAiBrief(kind: string, opts: Record<string, any> = {}): string {
  const platform = opts.platform || _detectPlatform(), surface = opts.surface || (typeof document !== "undefined" && typeof document.getElementById === "function" && document.getElementById("experience-preview") ? "local_setup" : "dashboard");
  const stages = {
    missing_host: ["缺少服务器公网 IPv4", "我准备搭建 OwnLine（Ubuntu 22.04+ 或 Debian 12+，带公网 IPv4）。请先确认我是否已有服务器，并一步步带我在云控制台找到公网 IPv4 地址。"],
    missing_ip: ["缺少服务器公网 IPv4", "我准备搭建 OwnLine（Ubuntu 22.04+ 或 Debian 12+，带公网 IPv4）。请一步步带我在云控制台找到公网 IPv4 地址，或给出高性价比选购建议。"],
    missing_pwd: ["缺少服务器登录凭据", "我有一台云服务器需要接入 OwnLine，目前缺少 SSH 登录密码或私钥。请一步步带我在云控制台找到「重置实例密码」并生效，由我本人填回本地页面。"],
    firewall: ["SSH 连通超时或云防火墙拦截", "我的云服务器接入 OwnLine 时连通超时。请一步步带我在云控制台「防火墙 / 安全组」添加入站放行规则：SSH 端口（默认 22）、80/TCP、8443/TCP、443/TCP 与 443/UDP。"],
    auth: ["SSH 密码或私钥验证未通过", "我的云服务器 SSH 验证未通过。请核对 Ubuntu 默认用户名是否为 ubuntu（或 root），并一步步带我在云控制台重置实例密码。"],
    tc_subaccount: ["缺少或未授权腾讯云只读子账号", "我需要在腾讯云后台创建或授权只读子账号以自动读取服务器实例：请带我在「访问管理 CAM -> 用户 -> 自定义创建」勾选编程访问，仅授予 QcloudLHReadOnlyAccess 与 QcloudCVMReadOnlyAccess，拿到 SecretId 和 SecretKey 后由我本人填回本地页面。"],
    cloud_general: ["准备云控制台权限与入站端口", "我正在配置 OwnLine 云服务器接入。请根据上述现场卡点，带我完成腾讯云只读子账号（QcloudLHReadOnlyAccess / QcloudCVMReadOnlyAccess）、入站端口（22、80/TCP、8443/TCP、443/TCP、443/UDP）或公网 IP 核查。"],
  };
  const [label, defBody] = stages[kind] || stages.cloud_general, portNum = Number(opts.sshPort) || 0;
  return sanitizeAiPromptText(`[现场状态：客户端=${platform} · 入口=${surface === "local_setup" ? "本机引导 (8765)" : "管理控制台"} · 卡点=${label}${portNum > 0 && portNum !== 22 ? ` · SSH目标端口=${portNum}` : ""}]\n${String(opts.basePrompt || "").trim() || defBody}\n安全与操控红线：所有密钥与密码仅由我本人在本地页面输入，严禁在对话窗口要求我发送密码、私钥或 SecretKey 明文；若操作受阻请指引我返回本地页面改填或切回手动方式。`, opts.extraSecrets);
}
const OWNLINE_MISSING_GUIDES: Record<string, [string, string, string, string, string, string, boolean]> = {
  missing_host: ["还没有服务器，或不确定地址填什么？", "Missing a server or public IP?", "可查看高性价比服务器推荐，或复制提示词发给你的 AI（豆包 / ChatGPT / Claude / Kimi）带你选购并找到公网 IPv4。", "View recommended servers or copy a prompt for your AI to locate your public IPv4.", "missing_host_guide", "", true],
  missing_ip: ["还没有服务器，或没找到公网 IP？", "Missing a server or public IP?", "可查看推荐服务器，或复制提示词发给你的 AI（豆包 / ChatGPT / Claude / Kimi）带你选购并查找公网 IPv4。", "View recommended servers or copy a prompt for your AI to locate your public IPv4.", "missing_host_guide", "", true],
  missing_pwd: ["缺少服务器登录密码", "Missing server password?", "在云控制台实例页面点击「重置密码」即可设置新密码；也可复制提示词让你的 AI 一步步带你操作。", "Reset the password in your cloud console, or copy this prompt for your AI.", "missing_pwd_guide", "", false],
  firewall: ["连接未响应 · 云防火墙可能未放行端口", "Port unreachable · Open cloud firewall", "请在云厂商后台安全组 / 防火墙放行 22、80/TCP、8443/TCP 与 443(TCP/UDP)，也可复制提示词让 AI 带你操作。", "Allow ports 22, 80/TCP, 8443/TCP, and 443(TCP/UDP) in your cloud firewall.", "firewall_guide", "ssh_timeout", false],
  auth: ["密码或密钥未通过验证", "Authentication failed", "如忘记初始密码，可在云控制台重置实例密码并重启生效；也可复制提示词让你的 AI 带你完成。", "Reset your root/ubuntu password in the cloud console, or ask your AI for step-by-step help.", "auth_guide", "ssh_auth_failed", false],
  tc_subaccount: ["还没有腾讯云只读子账号密钥？", "Missing Tencent Cloud read-only API keys?", "复制提示词发给你的 AI（豆包 / ChatGPT / Claude / Kimi），让它一步步带你在腾讯云建好只读子账号，拿到密钥填回上方即可。", "Copy a prompt for your AI to guide you through creating a read-only Tencent Cloud CAM sub-account.", "tc_subaccount_guide", "", false],
};
if (typeof window !== "undefined" && window) Object.assign(window, { sanitizeAiPromptText, compileOwnlineAiBrief, parseServerBundle, validatePasswordStrength, OWNLINE_MISSING_GUIDES });
