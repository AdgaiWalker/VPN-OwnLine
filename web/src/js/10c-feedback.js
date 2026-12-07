(() => {
  let _cachedSystemInfo = null;
  const $ = (id) => document.getElementById(id);
  const setDisp = (id, disp) => { const el = $(id); if (el) { el.hidden = disp === "none"; if (el.style) el.style.display = disp; } };
  const setText = (id, txt) => { const el = $(id); if (el) el.textContent = txt; };

  function toggleFeedbackDiagDetails() {
    const details = $("feedback-diag-details"), toggle = $("feedback-diag-toggle");
    if (!details) return;
    const expand = details.hidden || details.style.display === "none";
    details.hidden = !expand; details.style.display = expand ? "block" : "none";
    if (toggle) toggle.setAttribute("aria-expanded", String(expand));
    if (expand) details.textContent = JSON.stringify(buildDiagnosticSnapshot(), null, 2);
  }

  function updateFeedbackCharCount(val) {
    const count = (val || "").length, el = $("feedback-char-count");
    if (el) { el.hidden = count <= 1500; el.textContent = `${count}/2000`; }
  }

  function getPlatformSummary() {
    const ua = (typeof navigator !== "undefined" && navigator.userAgent) ? navigator.userAgent : "";
    const platform = /iPhone|iPad|iPod/i.test(ua) ? "iOS" : /Android/i.test(ua) ? "Android" : /Macintosh|Mac OS X/i.test(ua) ? "macOS" : /Windows/i.test(ua) ? "Windows" : /Linux/i.test(ua) ? "Linux" : "Unknown";
    const browser = /Chrome/i.test(ua) ? "Chrome" : (/Safari/i.test(ua) && !/Chrome/i.test(ua)) ? "Safari" : /Firefox/i.test(ua) ? "Firefox" : /Edg/i.test(ua) ? "Edge" : "Browser";
    return `${platform} · ${browser}`;
  }

  function buildDiagnosticSnapshot() {
    const ns = (typeof NODES !== "undefined" && Array.isArray(NODES)) ? NODES : [];
    const st = (typeof STATUS !== "undefined" && STATUS) ? STATUS : {};
    const verEl = typeof document !== "undefined" ? $("footer-version-tag") : null;
    const ver = (verEl && verEl.textContent) ? verEl.textContent.trim() : "v0.8.2";
    const sys = _cachedSystemInfo || {};
    const w = (typeof window !== "undefined" && window.innerWidth) || 1280, h = (typeof window !== "undefined" && window.innerHeight) || 800;
    return {
      version: sys.version || ver, commit: sys.commit || "release", os: sys.os || "Linux", arch: sys.arch || "x86_64", singbox: sys.singbox || "1.11+",
      platform: getPlatformSummary(), screen: `${w}x${h}`, time: new Date().toISOString(), node_count: ns.length,
      client_errors: (typeof window !== "undefined" && Array.isArray(window.__ownlineClientErrors)) ? window.__ownlineClientErrors.slice(-10) : [],
      ux_episodes: (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker && OwnlineUxTracker.getSnapshot)
        ? OwnlineUxTracker.getSnapshot()
        : ((typeof window !== "undefined" && Array.isArray(window.__ownlineUxEpisodes)) ? window.__ownlineUxEpisodes.slice(-20) : []),
      nodes: ns.map((n) => {
        const s = st[n.name] || {};
        return { name: n.name, type: n.type || "vless", role: n.role || "exit", health: n.health || "-", ok: s.ok !== undefined ? s.ok : null, ms: s.ms || null, cn_ok: s.cn_ok !== undefined ? s.cn_ok : null, cn_ms: s.cn_ms || null };
      }),
    };
  }

  function _glanceText(diag) {
    const zh = typeof isZh === "function" ? isZh() : true;
    return `${zh ? "现场指纹已就绪 · " : "Diagnostics Ready · "}${diag.version} (${diag.commit || "release"})`;
  }

  function fetchSystemInfoAsync() {
    if (_cachedSystemInfo) return;
    fetch("/api/system/version", { cache: "no-store" }).then((r) => r.json()).then((d) => {
      if (!d || !d.ok) return;
      _cachedSystemInfo = d;
      const diag = buildDiagnosticSnapshot();
      setText("feedback-diag-glance", _glanceText(diag));
      const details = $("feedback-diag-details");
      if (details && details.style.display === "block") details.textContent = JSON.stringify(diag, null, 2);
    }).catch(() => {});
  }

  function openFeedbackDialog() {
    const dlg = $("feedback-dialog"); if (!dlg) return;
    if ($("feedback-form")) $("feedback-form").reset();
    const msgEl = $("feedback-message"), contactEl = $("feedback-contact");
    [["ownline_draft_fb_msg", msgEl], ["ownline_draft_fb_contact", contactEl]].forEach(([key, el]) => {
      if (!el) return;
      try {
        const saved = sessionStorage.getItem(key); if (saved) el.value = saved;
        if (!el.dataset.draftBound) { el.dataset.draftBound = "1"; el.addEventListener("input", () => { try { sessionStorage.setItem(key, el.value); } catch (_) {} }); }
      } catch (_) {}
    });
    if (msgEl) msgEl.placeholder = typeof t === "function" ? t("feedback_msg_ph") : "描述问题或建议（选填）";
    updateFeedbackCharCount(msgEl ? msgEl.value : "");
    setDisp("feedback-status", "none"); setDisp("feedback-form", "block"); setDisp("feedback-success-card", "none");
    setDisp("feedback-diag-details", "none");
    if ($("feedback-diag-toggle")) $("feedback-diag-toggle").setAttribute("aria-expanded", "false");
    if ($("feedback-fallback-actions")) $("feedback-fallback-actions").open = false;
    if ($("btn-submit-feedback")) $("btn-submit-feedback").disabled = false;
    setText("btn-submit-feedback-text", typeof t === "function" ? t("feedback_btn_submit") : "一键发送给 AI 诊断库");
    setText("feedback-diag-glance", _glanceText(buildDiagnosticSnapshot()));
    fetchSystemInfoAsync();
    if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) OwnlineUxTracker.setRedline("feedback_submit");
    if (typeof dlg.showModal === "function") { if (!dlg.open) dlg.showModal(); } else dlg.setAttribute("open", "");
  }

  function ownlineSubmitFeedback(e) {
    if (e && e.preventDefault) e.preventDefault();
    const zh = typeof isZh === "function" ? isZh() : true;
    const statusEl = $("feedback-status"), submitBtn = $("btn-submit-feedback"), submitText = $("btn-submit-feedback-text");
    const message = (($("feedback-message") || {}).value || "").trim() || (zh ? "一键现场诊断上报（未填写文字描述）" : "One-click diagnostic report (no user description)");
    const contact = (($("feedback-contact") || {}).value || "").trim();
    if (submitBtn) submitBtn.disabled = true;
    if (submitText) submitText.textContent = typeof t === "function" ? t("feedback_submitting") : "正在发送...";
    if (statusEl) statusEl.style.display = "none";

    fetch("/api/feedback", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ type: "general", intent: "feedback", message, contact, diagnostics: buildDiagnosticSnapshot() }),
    })
      .then((r) => r.json().then((data) => { if (!r.ok || !data.ok) throw new Error((data && data.error) || ("HTTP " + r.status)); return data; }))
      .then(() => {
        if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker) OwnlineUxTracker.finishEpisode("completed", { episode: "redline_confirm", redline: "feedback_submit" });
        try { sessionStorage.removeItem("ownline_draft_fb_msg"); sessionStorage.removeItem("ownline_draft_fb_contact"); } catch (_) {}
        setDisp("feedback-form", "none"); setDisp("feedback-success-card", "block");
      })
      .catch((err) => {
        if (submitBtn) submitBtn.disabled = false;
        if (submitText) submitText.textContent = typeof t === "function" ? t("feedback_btn_submit") : "存入服务器底账";
        if (statusEl) { statusEl.textContent = (zh ? "自动发送失败：" : "Auto-send failed: ") + err.message; statusEl.style.color = "var(--bad)"; statusEl.style.display = "block"; }
        if ($("feedback-fallback-actions")) $("feedback-fallback-actions").open = true;
      });
  }

  function formatReport(isMd) {
    const zh = typeof isZh === "function" ? isZh() : true, diag = buildDiagnosticSnapshot();
    const message = (($("feedback-message") || {}).value || "").trim() || (zh ? "(未填写描述)" : "(No description provided)");
    const contact = (($("feedback-contact") || {}).value || "").trim() || (zh ? "(未填写联系方式)" : "(No contact info)");
    const fmtNode = (n, pfx) => {
      const hp = n.ok === true ? `${n.ms}ms` : (n.ok === false ? "异常" : "未测");
      const cp = n.cn_ok === true ? `${n.cn_ms}ms` : (n.cn_ok === false ? "阻断" : "未测");
      return `${pfx}${n.name} (${n.type}): health=${n.health}, 主控探活=${hp}, 国内探活=${cp}\n`;
    };
    const nodesTxt = (diag.nodes && diag.nodes.length) ? diag.nodes.map((n) => fmtNode(n, isMd ? "- " : "  - ")).join("") : (isMd ? "(当前无节点)\n" : (zh ? "  (当前无节点)\n" : "  (No nodes connected)\n"));
    if (isMd) {
      const cSec = (contact !== "(未填写联系方式)" && contact !== "(No contact info)") ? `### 联系方式 / Contact\n${contact}\n\n` : "";
      return `### 详细描述 / Description\n${message}\n\n${cSec}### 运行环境与版本指纹 / Environment Fingerprint\n- **Evergreen Version**: \`${diag.version} (${diag.commit || "release"})\`\n- **Host System**: \`${diag.os} (${diag.arch}, sing-box ${diag.singbox})\`\n- **Client Platform**: \`${diag.platform} (${diag.screen})\`\n- **Timestamp**: \`${diag.time}\`\n\n### 节点状态切片 / Node Status\n\`\`\`\n${nodesTxt}\`\`\`\n\n<!-- Generated by Evergreen OwnLine Dogfooding Loop -->\n`;
    }
    return `=== Evergreen · OwnLine ${zh ? "排障反馈报告" : "Feedback Report"} ===\n${zh ? "【描述】: " : "[Description]: "}${message}\n${zh ? "【联系方式】: " : "[Contact]: "}${contact}\n${zh ? "【版本指纹】: " : "[Version]: "}${diag.version} (Commit: ${diag.commit || "release"})\n${zh ? "【宿主底座】: " : "[Host]: "}${diag.os} (${diag.arch}, sing-box ${diag.singbox})\n${zh ? "【客户端环境】: " : "[Client]: "}${diag.platform} (${diag.screen})\n${zh ? "【时间】: " : "[Time]: "}${diag.time}\n\n${zh ? "[节点状态现场]:\n" : "[Node Status]:\n"}${nodesTxt}`;
  }

  function openMailToAuthor() {
    const zh = typeof isZh === "function" ? isZh() : true, msg = (($("feedback-message") || {}).value || "").trim();
    const subject = `[Evergreen] ${zh ? "反馈与诊断" : "Feedback Report"}${msg ? " - " + (msg.length > 25 ? msg.slice(0, 25) + "..." : msg) : ""}`;
    if (typeof window !== "undefined") window.location.href = `mailto:praxiswalker@gmail.com?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(formatReport(false))}`;
  }

  function fallbackCopy(text, cb) {
    if (typeof document === "undefined") return;
    const ta = Object.assign(document.createElement("textarea"), { value: text });
    ta.style.position = "fixed"; ta.style.opacity = "0";
    document.body.appendChild(ta); ta.select();
    try { document.execCommand("copy"); if (cb) cb(); }
    catch (_) { const st = $("feedback-status"); if (st) { st.textContent = "无法自动复制，请展开诊断信息手动复制"; st.style.color = "var(--bad)"; st.style.display = "block"; } }
    document.body.removeChild(ta);
  }

  function ownlineCopyFeedbackAndDiag(btn) {
    const zh = typeof isZh === "function" ? isZh() : true, report = formatReport(false);
    const onCopied = () => {
      if (typeof toast === "function") toast(typeof t === "function" ? t("feedback_copied") : (zh ? "排障报告已复制！可直接发邮件给作者：praxiswalker@gmail.com" : "Report copied! Email to praxiswalker@gmail.com"));
      else if (btn) { const orig = btn.textContent; btn.textContent = zh ? "已复制！" : "Copied!"; setTimeout(() => { btn.textContent = orig; }, 1600); }
    };
    if (typeof navigator !== "undefined" && navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(report).then(onCopied).catch(() => fallbackCopy(report, onCopied));
    else fallbackCopy(report, onCopied);
  }

  function openGitHubIssue() {
    const msg = (($("feedback-message") || {}).value || "").trim();
    const title = "[Feedback]: " + (msg ? (msg.length > 30 ? msg.slice(0, 30) + "..." : msg) : "问题与建议反馈");
    if (typeof window !== "undefined") window.open(`https://github.com/AdgaiWalker/VPN-OwnLine/issues/new?title=${encodeURIComponent(title)}&body=${encodeURIComponent(formatReport(true))}`, "_blank", "noopener,noreferrer");
  }

  if (typeof window !== "undefined") {
    window.openFeedbackDialog = openFeedbackDialog;
    window.toggleFeedbackDiagDetails = toggleFeedbackDiagDetails;
    window.updateFeedbackCharCount = updateFeedbackCharCount;
    window.ownlineSubmitFeedback = ownlineSubmitFeedback;
    window.ownlineCopyFeedbackAndDiag = ownlineCopyFeedbackAndDiag;
    window.openMailToAuthor = openMailToAuthor;
    window.openGitHubIssue = openGitHubIssue;
  }
})();
