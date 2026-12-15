(() => {
  let _cachedSystemInfo = null;
  const $ = (id) => document.getElementById(id), setDisp = (id, d) => { const el = $(id); if (el) { el.hidden = d === "none"; if (el.style) el.style.display = d; } }, setText = (id, t) => { const el = $(id); if (el) el.textContent = t; };
  const clearFbInv = () => ["feedback-message", "feedback-contact"].forEach((id) => { const el = $(id); el?.removeAttribute?.("aria-invalid"); el?.removeAttribute?.("aria-describedby"); });
  const failFb = (el, msg) => { const st = $("feedback-status"); if (st) { st.textContent = msg; if (st.style) { st.style.color = "var(--bad)"; st.style.display = "block"; } st.hidden = false; } if (el) { el.setAttribute?.("aria-invalid", "true"); el.setAttribute?.("aria-describedby", "feedback-status"); el.focus?.(); } };
  function toggleFeedbackDiagDetails() {
    const d = $("feedback-diag-details"), tg = $("feedback-diag-toggle"); if (!d) return;
    const exp = d.hidden || d.style.display === "none"; d.hidden = !exp; d.style.display = exp ? "block" : "none";
    tg?.setAttribute("aria-expanded", String(exp)); if (exp) d.textContent = JSON.stringify(buildDiagnosticSnapshot(), null, 2);
  }
  function updateFeedbackCharCount(val) { const c = (val || "").length, el = $("feedback-char-count"); if (el) { el.hidden = c <= 1500; el.textContent = `${c}/2000`; } }
  function getPlatformSummary() {
    const ua = typeof navigator !== "undefined" ? (navigator.userAgent || "") : "";
    return `${/iPhone|iPad|iPod/i.test(ua) ? "iOS" : /Android/i.test(ua) ? "Android" : /Macintosh|Mac OS X/i.test(ua) ? "macOS" : /Windows/i.test(ua) ? "Windows" : /Linux/i.test(ua) ? "Linux" : "Unknown"} · ${/Chrome/i.test(ua) ? "Chrome" : (/Safari/i.test(ua) && !/Chrome/i.test(ua)) ? "Safari" : /Firefox/i.test(ua) ? "Firefox" : /Edg/i.test(ua) ? "Edge" : "Browser"}`;
  }
  function buildDiagnosticSnapshot() {
    const ns = (typeof NODES !== "undefined" && Array.isArray(NODES)) ? NODES : [], st = (typeof STATUS !== "undefined" && STATUS) || {};
    const ver = (typeof document !== "undefined" ? $("footer-version-tag")?.textContent?.trim() : "") || "v1.0.3", sys = _cachedSystemInfo || {};
    return {
      version: sys.version || ver, commit: sys.commit || "release", os: sys.os || "Linux", arch: sys.arch || "x86_64", singbox: sys.singbox || "1.11+",
      platform: getPlatformSummary(), screen: `${(typeof window !== "undefined" && window.innerWidth) || 1280}x${(typeof window !== "undefined" && window.innerHeight) || 800}`,
      time: new Date().toISOString(), node_count: ns.length,
      client_errors: (typeof window !== "undefined" && Array.isArray(window.__ownlineClientErrors)) ? window.__ownlineClientErrors.slice(-10) : [],
      ux_episodes: (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker?.getSnapshot) ? OwnlineUxTracker.getSnapshot() : ((typeof window !== "undefined" && Array.isArray(window.__ownlineUxEpisodes)) ? window.__ownlineUxEpisodes.slice(-20) : []),
      nodes: ns.map((n) => { const s = st[n.name] || {}; return { name: n.name, type: n.type || "vless", role: n.role || "exit", health: n.health || "-", ok: s.ok ?? null, ms: s.ms || null, cn_ok: s.cn_ok ?? null, cn_ms: s.cn_ms || null }; }),
    };
  }
  const _glance = (d) => `${(typeof isZh === "function" ? isZh() : true) ? "现场指纹已就绪 · " : "Diagnostics Ready · "}${d.version} (${d.commit || "release"})`;
  function fetchSystemInfoAsync() {
    if (_cachedSystemInfo) return;
    fetch("/api/system/version", { cache: "no-store" }).then((r) => r.json()).then((d) => { if (!d?.ok) return; _cachedSystemInfo = d; const dg = buildDiagnosticSnapshot(); setText("feedback-diag-glance", _glance(dg)); const det = $("feedback-diag-details"); if (det?.style.display === "block") det.textContent = JSON.stringify(dg, null, 2); }).catch(() => {});
  }
  function openFeedbackDialog() {
    const dlg = $("feedback-dialog"); if (!dlg) return;
    const form = $("feedback-form"); form?.reset?.(); clearFbInv();
    if (form && !form.dataset?.valBound && typeof form.addEventListener === "function") {
      if (form.dataset) form.dataset.valBound = "1";
      form.addEventListener("input", (e) => { if (e.target?.getAttribute?.("aria-invalid") === "true") { e.target.removeAttribute("aria-invalid"); e.target.removeAttribute("aria-describedby"); setDisp("feedback-status", "none"); } });
    }
    const msgEl = $("feedback-message"), contactEl = $("feedback-contact");
    ([["ownline_draft_fb_msg", msgEl], ["ownline_draft_fb_contact", contactEl]] as [string, HTMLElement | null][]).forEach(([k, el]) => {
      if (!el) return;
      try { const s = sessionStorage.getItem(k); if (s) el.value = s; if (!el.dataset?.draftBound && typeof el.addEventListener === "function") { if (el.dataset) el.dataset.draftBound = "1"; el.addEventListener("input", () => { try { sessionStorage.setItem(k, el.value); } catch (_) {} }); } } catch (_) {}
    });
    if (msgEl) msgEl.placeholder = typeof t === "function" ? t("feedback_msg_ph") : "描述问题或建议（选填）";
    updateFeedbackCharCount(msgEl ? msgEl.value : "");
    setDisp("feedback-status", "none"); setDisp("feedback-form", "block"); setDisp("feedback-success-card", "none"); setDisp("feedback-diag-details", "none");
    $("feedback-diag-toggle")?.setAttribute("aria-expanded", "false"); if ($("feedback-fallback-actions")) $("feedback-fallback-actions").open = false; if ($("btn-submit-feedback")) $("btn-submit-feedback").disabled = false;
    setText("btn-submit-feedback-text", typeof t === "function" ? t("feedback_btn_submit") : "一键发送给 AI 诊断库"); setText("feedback-diag-glance", _glance(buildDiagnosticSnapshot()));
    fetchSystemInfoAsync(); if (typeof OwnlineUxTracker !== "undefined") OwnlineUxTracker?.setRedline("feedback_submit");
    if (typeof dlg.showModal === "function") { if (!dlg.open) dlg.showModal(); } else dlg.setAttribute("open", "");
  }
  function ownlineSubmitFeedback(e) {
    e?.preventDefault?.();
    const zh = typeof isZh === "function" ? isZh() : true, msgEl = $("feedback-message"), contactEl = $("feedback-contact"), statusEl = $("feedback-status"), btn = $("btn-submit-feedback"), btnTxt = $("btn-submit-feedback-text");
    clearFbInv();
    const rawMsg = (msgEl?.value || "").trim(), contact = (contactEl?.value || "").trim();
    if (rawMsg.length > 2000) return failFb(msgEl, zh ? "反馈描述最多 2000 个字符。" : "Description must be 2000 characters or fewer.");
    if (contact.length > 128) return failFb(contactEl, zh ? "联系方式最多 128 个字符。" : "Contact must be 128 characters or fewer.");
    const message = rawMsg || (zh ? "一键现场诊断上报（未填写文字描述）" : "One-click diagnostic report (no user description)");
    if (btn) btn.disabled = true; if (btnTxt) btnTxt.textContent = typeof t === "function" ? t("feedback_submitting") : "正在发送..."; setDisp("feedback-status", "none");
    fetch("/api/feedback", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ type: "general", intent: "feedback", message, contact, diagnostics: buildDiagnosticSnapshot() }) })
      .then((r) => r.json().then((d) => { if (!r.ok || !d.ok) throw new Error(d?.error || ("HTTP " + r.status)); return d; }))
      .then(() => { if (typeof OwnlineUxTracker !== "undefined") OwnlineUxTracker?.finishEpisode("completed", { episode: "redline_confirm", redline: "feedback_submit" }); try { sessionStorage.removeItem("ownline_draft_fb_msg"); sessionStorage.removeItem("ownline_draft_fb_contact"); } catch (_) {} setDisp("feedback-form", "none"); setDisp("feedback-success-card", "block"); })
      .catch((err) => { if (btn) btn.disabled = false; if (btnTxt) btnTxt.textContent = typeof t === "function" ? t("feedback_btn_submit") : "存入服务器底账"; if (statusEl) { statusEl.textContent = (zh ? "自动发送失败：" : "Auto-send failed: ") + err.message; statusEl.style.color = "var(--bad)"; statusEl.style.display = "block"; statusEl.hidden = false; } if ($("feedback-fallback-actions")) $("feedback-fallback-actions").open = true; });
  }
  function formatReport(isMd) {
    const clean = (s) => { let v = String(s || ""); if (typeof redactLog === "function") v = redactLog(v); if (typeof sanitizeAiPromptText === "function") v = sanitizeAiPromptText(v); return v; };
    const zh = typeof isZh === "function" ? isZh() : true, d = buildDiagnosticSnapshot(), rawM = ($("feedback-message")?.value || "").trim(), rawC = ($("feedback-contact")?.value || "").trim(), msg = rawM ? clean(rawM) : (zh ? "(未填写描述)" : "(No description provided)"), c = rawC ? clean(rawC) : (zh ? "(未填写联系方式)" : "(No contact info)");
    const nt = d.nodes?.length ? d.nodes.map((n) => `${isMd ? "- " : "  - "}${n.name} (${n.type}): health=${n.health}, 主控探活=${n.ok === true ? `${n.ms}ms` : (n.ok === false ? "异常" : "未测")}, 国内探活=${n.cn_ok === true ? `${n.cn_ms}ms` : (n.cn_ok === false ? "阻断" : "未测")}\n`).join("") : (isMd ? "(当前无节点)\n" : (zh ? "  (当前无节点)\n" : "  (No nodes connected)\n"));
    return isMd ? `### 详细描述 / Description\n${msg}\n\n${(c !== "(未填写联系方式)" && c !== "(No contact info)") ? `### 联系方式 / Contact\n${c}\n\n` : ""}### 运行环境与版本指纹 / Environment Fingerprint\n- **Evergreen Version**: \`${d.version} (${d.commit || "release"})\`\n- **Host System**: \`${d.os} (${d.arch}, sing-box ${d.singbox})\`\n- **Client Platform**: \`${d.platform} (${d.screen})\`\n- **Timestamp**: \`${d.time}\`\n\n### 节点状态切片 / Node Status\n\`\`\`\n${nt}\`\`\`\n\n<!-- Generated by Evergreen OwnLine Dogfooding Loop -->\n`
      : `=== Evergreen · OwnLine ${zh ? "排障反馈报告" : "Feedback Report"} ===\n${zh ? "【描述】: " : "[Description]: "}${msg}\n${zh ? "【联系方式】: " : "[Contact]: "}${c}\n${zh ? "【版本指纹】: " : "[Version]: "}${d.version} (Commit: ${d.commit || "release"})\n${zh ? "【宿主底座】: " : "[Host]: "}${d.os} (${d.arch}, sing-box ${d.singbox})\n${zh ? "【客户端环境】: " : "[Client]: "}${d.platform} (${d.screen})\n${zh ? "【时间】: " : "[Time]: "}${d.time}\n\n${zh ? "[节点状态现场]:\n" : "[Node Status]:\n"}${nt}`;
  }
  function openMailToAuthor() { const zh = typeof isZh === "function" ? isZh() : true, m = ($("feedback-message")?.value || "").trim(), sub = `[Evergreen] ${zh ? "反馈与诊断" : "Feedback Report"}${m ? " - " + (m.length > 25 ? m.slice(0, 25) + "..." : m) : ""}`; if (typeof window !== "undefined") window.location.href = `mailto:praxiswalker@gmail.com?subject=${encodeURIComponent(sub)}&body=${encodeURIComponent(formatReport(false))}`; }
  function ownlineCopyFeedbackAndDiag(btn) {
    const zh = typeof isZh === "function" ? isZh() : true, rep = formatReport(false);
    const onOk = () => { if (typeof toast === "function") toast(typeof t === "function" ? t("feedback_copied") : (zh ? "排障报告已复制！可直接发邮件给作者：praxiswalker@gmail.com" : "Report copied! Email to praxiswalker@gmail.com")); else if (btn) { const o = btn.textContent; btn.textContent = zh ? "已复制！" : "Copied!"; setTimeout(() => { btn.textContent = o; }, 1600); } };
    const onFail = () => { const st = $("feedback-status"); if (st) { st.textContent = "无法自动复制，请展开诊断信息手动复制"; st.style.color = "var(--bad)"; st.style.display = "block"; } };
    if (typeof copySetupText === "function") copySetupText(rep).then((ok) => ok ? onOk() : onFail()); else if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) navigator.clipboard.writeText(rep).then(onOk).catch(onFail); else onFail();
  }
  function openGitHubIssue() { const m = ($("feedback-message")?.value || "").trim(), title = "[Feedback]: " + (m ? (m.length > 30 ? m.slice(0, 30) + "..." : m) : "问题与建议反馈"); if (typeof window !== "undefined") window.open(`https://github.com/AdgaiWalker/VPN-OwnLine/issues/new?title=${encodeURIComponent(title)}&body=${encodeURIComponent(formatReport(true))}`, "_blank", "noopener,noreferrer"); }
  if (typeof window !== "undefined") {
    window.openFeedbackDialog = openFeedbackDialog; window.toggleFeedbackDiagDetails = toggleFeedbackDiagDetails;
    window.updateFeedbackCharCount = updateFeedbackCharCount; window.ownlineSubmitFeedback = ownlineSubmitFeedback;
    window.ownlineCopyFeedbackAndDiag = ownlineCopyFeedbackAndDiag; window.openMailToAuthor = openMailToAuthor; window.openGitHubIssue = openGitHubIssue;
  }
})();
