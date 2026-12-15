(() => {
  let _latestUpdateData = null, _isUpgrading = false;
  const $ = (id) => document.getElementById(id), setText = (id, t) => { const el = $(id); if (el) el.textContent = t; }, setDisp = (id, d) => { const el = $(id); if (el) { el.hidden = d === "none"; if (el.style) el.style.display = d; } };
  const allowRetry = () => { _isUpgrading = false; setDisp("update-action-box", "block"); if ($("btn-check-update")) $("btn-check-update").disabled = false; };
  const updateVersionBadges = (v) => { if (v) { setText("current-version-tag", v); setText("footer-version-tag", v); } };
  function ownlineCheckUpdate(isManual) {
    const btn = $("btn-check-update"), bt = $("btn-check-update-text"), zh = isZh(), rst = () => { if (btn) btn.disabled = false; if (bt) bt.textContent = t("btn_check_update"); };
    if (btn) btn.disabled = true; if (bt) bt.textContent = t("btn_checking");
    fetch("/api/system/check_update" + (isManual ? "?force=1" : ""), { cache: "no-store" }).then((r) => { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); }).then((d) => {
      rst();
      if (!d?.ok) { if (isManual) { setText("update-status-title", zh ? "检查更新失败" : "Check Failed"); setText("update-status-desc", d?.error || (zh ? "网络超时" : "Network timeout")); } return; }
      _latestUpdateData = d; updateVersionBadges(d.current_version);
      if (d.has_update) { setDisp("settings-update-dot", "inline-block"); setDisp("update-action-box", "block"); setText("update-status-title", (zh ? "发现新版本 " : "Update Available: ") + d.latest_version); setText("update-status-desc", zh ? "点击下方查看更新详情" : "Click below to review and upgrade"); setText("update-target-version", d.latest_version); setText("update-changelog", d.changelog || (zh ? "包含性能优化与稳健性改进。" : "Contains bug fixes and performance improvements.")); }
      else { setDisp("settings-update-dot", "none"); setDisp("update-action-box", "none"); setText("update-status-title", t("update_status_latest")); setText("update-status-desc", ""); }
    }).catch((err) => { rst(); if (isManual) { setText("update-status-title", zh ? "检查更新失败" : "Check Failed"); setText("update-status-desc", err.message || (zh ? "网络超时" : "Network timeout")); } });
  }
  async function ownlinePerformUpgrade() {
    if (_isUpgrading) return;
    const target = _latestUpdateData?.latest_version || "latest", zh = isZh(), msg = (t("confirm_upgrade_desc") || "").replace("{version}", target), ux = typeof OwnlineUxTracker !== "undefined" ? OwnlineUxTracker : null;
    ux?.setRedline("system_upgrade");
    const ok = typeof dialog === "function" ? await dialog({ title: t("confirm_upgrade_title"), message: msg, confirmText: t("btn_upgrade_now"), danger: true }) : (typeof window !== "undefined" && typeof window.confirm === "function" ? window.confirm(msg) : true);
    if (!ok) { ux?.finishEpisode("cancelled", { redline: "system_upgrade" }); return; }
    _isUpgrading = true; setDisp("update-action-box", "none"); setDisp("update-progress-box", "block"); if ($("btn-check-update")) $("btn-check-update").disabled = true;
    const readJ = (r: any) => typeof r?.text === "function" ? r.text().then((t) => { try { return t ? JSON.parse(t) : {}; } catch (_) { return {}; } }) : r.json();
    fetch("/api/system/upgrade", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ target_version: target }) }).then(readJ).then((res) => {
      if (!res?.ok) { allowRetry(); setDisp("update-progress-box", "none"); setText("update-status-title", zh ? "启动升级失败" : "Upgrade Failed to Start"); setText("update-status-desc", res?.error || (zh ? "请稍后重试" : "Please retry later")); return; }
      ux?.finishEpisode("completed", { redline: "system_upgrade" }); if (!res.job_id) { allowRetry(); setText("update-progress-title", zh ? "无法确认升级状态" : "Upgrade status unavailable"); return; }
      pollForRecovery(0, res.job_id);
    }).catch(() => { allowRetry(); setText("update-progress-title", zh ? "无法确认升级状态" : "Upgrade status unavailable"); });
  }
  function pollForRecovery(att, jobId) {
    const zh = isZh();
    if (att > 320) { allowRetry(); setText("update-progress-title", zh ? "升级耗时较长" : "Taking longer than usual"); setText("update-progress-desc", zh ? "请手动刷新页面确认服务是否恢复。" : "Please refresh the page to check service status."); return; }
    if (att >= 10) setText("update-progress-desc", zh ? `服务热重启中（已等待 ${Math.round(att * 1.5)} 秒），也可手动刷新确认。` : `Restarting service (${Math.round(att * 1.5)}s elapsed); you may also refresh manually.`);
    setTimeout(() => {
      fetch("/api/system/upgrade-status?id=" + encodeURIComponent(jobId), { cache: "no-store" }).then((r) => { if (!r.ok) throw new Error("not ready"); return r.json(); }).then((d) => {
        if (d?.ok && d.status === "succeeded") { setText("update-progress-title", zh ? "升级完成！" : "Upgrade Complete!"); setText("update-progress-desc", zh ? "服务已就绪，正在刷新界面..." : "Service reloaded. Refreshing page…"); setTimeout(() => { if (typeof window !== "undefined") window.location?.reload?.(); }, 1200); }
        else if (d?.ok && d.status === "failed") {
          allowRetry();
          const detail = typeof d.error === "string" && d.error.trim() ? d.error.trim().slice(0, 180) : "";
          setText("update-progress-title", zh ? "升级失败" : "Upgrade failed");
          setText("update-progress-desc", detail ? (zh ? `失败原因：${detail}` : `Reason: ${detail}`) : (zh ? "请检查服务器状态后重试。" : "Check the server and retry."));
        }
        else pollForRecovery(att + 1, jobId);
      }).catch(() => pollForRecovery(att + 1, jobId));
    }, 1500);
  }
  function ownlineChangeDomain(e) {
    e?.preventDefault?.();
    const inp = $("custom-domain-input"), btn = $("btn-save-domain"), st = $("custom-domain-status"), zh = typeof isZh === "function" ? isZh() : true, setSt = (c, m) => { if (st) { if (st.style) st.style.color = c; st.textContent = m; } };
    const domain = String(inp?.value || "").trim().toLowerCase().replace(/^[a-z0-9+.-]+:\/\//, "").replace(/[/?#][\s\S]*$/, "").replace(/:\d+$/, "").replace(/\.+$/, "").trim();
    if (inp && domain) inp.value = domain; if (!domain) return setSt("var(--bad, #dc2626)", zh ? "请输入域名（例如 vpn.example.com）。" : "Please enter a domain.");
    if (btn) btn.disabled = true; setSt("", zh ? "正在校验解析并切换管理域名..." : "Validating DNS & binding domain...");
    fetch("/api/domain/change", { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ domain }) }).then((r: any) => typeof r?.text === "function" ? r.text().then((t) => { try { return t ? JSON.parse(t) : {}; } catch (_) { return {}; } }) : r.json()).then((res) => {
      if (!res?.ok) return setSt("var(--bad, #dc2626)", res?.error || (zh ? "域名绑定未完成。" : "Failed to bind domain."));
      setText("current-domain-tag", res.domain); setSt("var(--ok, #16a34a)", zh ? "已切换至新地址：" : "Switched to: ");
      if (st && res.dashboard_url && /^https:\/\//.test(res.dashboard_url)) st.appendChild(Object.assign(document.createElement("a"), { href: res.dashboard_url, target: "_blank", rel: "noopener noreferrer", textContent: res.dashboard_url }));
    }).catch(() => setSt("var(--bad, #dc2626)", zh ? "域名切换未完成或连接已断开，请尝试打开新域名访问。" : "Request interrupted; check your new domain URL.")).finally(() => { if (btn) btn.disabled = false; });
  }
  function initUpdater() {
    Object.assign(window, { ownlineCheckUpdate, ownlinePerformUpgrade, ownlineUpdateVersionBadges: updateVersionBadges, ownlineChangeDomain });
    const sched = () => setTimeout(() => ownlineCheckUpdate(false), 2500);
    if (typeof document !== "undefined" && document.visibilityState === "hidden" && typeof document.addEventListener === "function") {
      const onVis = () => { if (document.visibilityState === "visible") { document.removeEventListener("visibilitychange", onVis); sched(); } }; document.addEventListener("visibilitychange", onVis);
    } else sched();
  }
  if (typeof window !== "undefined") Object.assign(window, { initUpdater, ownlineCheckUpdate, ownlinePerformUpgrade, ownlineUpdateVersionBadges: updateVersionBadges, ownlineChangeDomain });
})();
