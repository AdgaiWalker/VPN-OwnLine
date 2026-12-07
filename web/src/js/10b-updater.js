(() => {
  let _latestUpdateData = null, _isUpgrading = false;
  const $ = (id) => document.getElementById(id);
  const setText = (id, text) => { const el = $(id); if (el) el.textContent = text; };
  const setDisp = (id, disp) => { const el = $(id); if (el) { el.hidden = disp === "none"; if (el.style) el.style.display = disp; } };
  const allowRetry = () => { _isUpgrading = false; setDisp("update-action-box", "block"); if ($("btn-check-update")) $("btn-check-update").disabled = false; };
  const updateVersionBadges = (v) => { if (v) { setText("current-version-tag", v); setText("footer-version-tag", v); } };

  function ownlineCheckUpdate(isManual) {
    const btn = $("btn-check-update"), btnText = $("btn-check-update-text"), zh = isZh();
    if (btn) btn.disabled = true;
    if (btnText) btnText.textContent = t("btn_checking");
    fetch("/api/system/check_update" + (isManual ? "?force=1" : ""), { cache: "no-store" })
      .then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); })
      .then((data) => {
        if (btn) btn.disabled = false;
        if (btnText) btnText.textContent = t("btn_check_update");
        if (!data || !data.ok) {
          if (isManual) { setText("update-status-title", zh ? "检查更新失败" : "Check Failed"); setText("update-status-desc", (data && data.error) || (zh ? "网络超时" : "Network timeout")); }
          return;
        }
        _latestUpdateData = data;
        updateVersionBadges(data.current_version);
        if (data.has_update) {
          setDisp("settings-update-dot", "inline-block");
          setText("update-status-title", (zh ? "发现新版本 " : "Update Available: ") + data.latest_version);
          setText("update-status-desc", zh ? "点击下方查看更新详情" : "Click below to review and upgrade");
          setDisp("update-action-box", "block");
          setText("update-target-version", data.latest_version);
          setText("update-changelog", data.changelog || (zh ? "包含性能优化与稳健性改进。" : "Contains bug fixes and performance improvements."));
        } else {
          setDisp("settings-update-dot", "none");
          setText("update-status-title", t("update_status_latest"));
          setText("update-status-desc", "");
          setDisp("update-action-box", "none");
        }
      })
      .catch((err) => {
        if (btn) btn.disabled = false;
        if (btnText) btnText.textContent = t("btn_check_update");
        if (isManual) { setText("update-status-title", zh ? "检查更新失败" : "Check Failed"); setText("update-status-desc", err.message || (zh ? "网络超时" : "Network timeout")); }
      });
  }

  async function ownlinePerformUpgrade() {
    if (_isUpgrading) return;
    const target = (_latestUpdateData && _latestUpdateData.latest_version) || "latest", zh = isZh();
    const confirmMsg = (t("confirm_upgrade_desc") || "").replace("{version}", target);
    const ux = typeof OwnlineUxTracker !== "undefined" ? OwnlineUxTracker : null;
    if (ux) ux.setRedline("system_upgrade");
    const confirmed = typeof dialog === "function"
      ? await dialog({ title: t("confirm_upgrade_title"), message: confirmMsg, confirmText: t("btn_upgrade_now"), danger: true })
      : (typeof window !== "undefined" && typeof window.confirm === "function" ? window.confirm(confirmMsg) : true);
    if (!confirmed) { if (ux) ux.finishEpisode("cancelled", { redline: "system_upgrade" }); return; }

    _isUpgrading = true;
    setDisp("update-action-box", "none"); setDisp("update-progress-box", "block");
    if ($("btn-check-update")) $("btn-check-update").disabled = true;
    fetch("/api/system/upgrade", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ target_version: target }) })
      .then((r) => r.json())
      .then((res) => {
        if (!res || !res.ok) {
          allowRetry(); setDisp("update-progress-box", "none");
          setText("update-status-title", zh ? "启动升级失败" : "Upgrade Failed to Start");
          setText("update-status-desc", (res && res.error) || (zh ? "请稍后重试" : "Please retry later"));
          return;
        }
        if (ux) ux.finishEpisode("completed", { redline: "system_upgrade" });
        if (!res.job_id) { allowRetry(); setText("update-progress-title", zh ? "无法确认升级状态" : "Upgrade status unavailable"); return; }
        pollForRecovery(0, res.job_id);
      })
      .catch(() => { allowRetry(); setText("update-progress-title", zh ? "无法确认升级状态" : "Upgrade status unavailable"); });
  }

  function pollForRecovery(attempt, jobId) {
    const zh = isZh();
    if (attempt > 320) {
      allowRetry();
      setText("update-progress-title", zh ? "升级耗时较长" : "Taking longer than usual");
      setText("update-progress-desc", zh ? "请手动刷新页面确认服务是否恢复。" : "Please refresh the page to check service status.");
      return;
    }
    if (attempt >= 10) {
      const elapsed = Math.round(attempt * 1.5);
      setText("update-progress-desc", zh ? `服务热重启中（已等待 ${elapsed} 秒），也可手动刷新确认。` : `Restarting service (${elapsed}s elapsed); you may also refresh manually.`);
    }
    setTimeout(() => {
      fetch("/api/system/upgrade-status?id=" + encodeURIComponent(jobId), { cache: "no-store" })
        .then((r) => { if (!r.ok) throw new Error("not ready"); return r.json(); })
        .then((data) => {
          if (data && data.ok && data.status === "succeeded") {
            setText("update-progress-title", zh ? "升级完成！" : "Upgrade Complete!");
            setText("update-progress-desc", zh ? "服务已就绪，正在刷新界面..." : "Service reloaded. Refreshing page…");
            setTimeout(() => { if (typeof window !== "undefined" && window.location && window.location.reload) window.location.reload(); }, 1200);
          } else if (data && data.ok && data.status === "failed") {
            allowRetry();
            setText("update-progress-title", zh ? "升级失败" : "Upgrade failed");
            setText("update-progress-desc", zh ? "请检查服务器状态后重试。" : "Check the server and retry.");
          } else pollForRecovery(attempt + 1, jobId);
        })
        .catch(() => pollForRecovery(attempt + 1, jobId));
    }, 1500);
  }

  function ownlineChangeDomain(event) {
    if (event && event.preventDefault) event.preventDefault();
    const input = $("custom-domain-input"), btn = $("btn-save-domain"), st = $("custom-domain-status");
    const zh = typeof isZh === "function" ? isZh() : true;
    const setSt = (color, msg) => { if (st) { if (st.style) st.style.color = color; st.textContent = msg; } };
    const domain = (input ? String(input.value || "").trim().toLowerCase() : "").replace(/^[a-z0-9+.-]+:\/\//, "").replace(/[/?#][\s\S]*$/, "").replace(/:\d+$/, "").replace(/\.+$/, "").trim();
    if (input && domain) input.value = domain;
    if (!domain) return setSt("var(--bad, #dc2626)", zh ? "请输入域名（例如 vpn.example.com）。" : "Please enter a domain.");
    if (btn) btn.disabled = true;
    setSt("", zh ? "正在校验解析并切换管理域名..." : "Validating DNS & binding domain...");
    fetch("/api/domain/change", { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ domain }) })
      .then((r) => r.json())
      .then((res) => {
        if (!res || !res.ok) return setSt("var(--bad, #dc2626)", (res && res.error) || (zh ? "域名绑定未完成。" : "Failed to bind domain."));
        setText("current-domain-tag", res.domain);
        setSt("var(--ok, #16a34a)", zh ? "已切换至新地址：" : "Switched to: ");
        if (st && res.dashboard_url && /^https:\/\//.test(res.dashboard_url)) {
          st.appendChild(Object.assign(document.createElement("a"), { href: res.dashboard_url, target: "_blank", rel: "noopener noreferrer", textContent: res.dashboard_url }));
        }
      })
      .catch(() => setSt("var(--bad, #dc2626)", zh ? "域名切换未完成或连接已断开，请尝试打开新域名访问。" : "Request interrupted; check your new domain URL."))
      .finally(() => { if (btn) btn.disabled = false; });
  }

  function initUpdater() {
    Object.assign(window, { ownlineCheckUpdate, ownlinePerformUpgrade, ownlineUpdateVersionBadges: updateVersionBadges, ownlineChangeDomain });
    const schedule = () => setTimeout(() => ownlineCheckUpdate(false), 2500);
    if (typeof document !== "undefined" && document.visibilityState === "hidden" && document.addEventListener) {
      const onVis = () => { if (document.visibilityState === "visible") { document.removeEventListener("visibilitychange", onVis); schedule(); } };
      document.addEventListener("visibilitychange", onVis);
    } else schedule();
  }

  if (typeof window !== "undefined") Object.assign(window, { initUpdater, ownlineCheckUpdate, ownlinePerformUpgrade, ownlineUpdateVersionBadges: updateVersionBadges, ownlineChangeDomain });
})();
