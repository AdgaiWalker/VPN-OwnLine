import { useEffect, useRef, useState } from "preact/hooks";
import { Icon, SecretInput, useAsyncAction } from "../../kit";
import {
  APP_VERSION,
  decryptBackupPayload,
  encryptBackupPayload,
  isEncryptedBackupEnvelope,
  isValidUsername,
  redactLog,
  sanitizeAiPromptText,
  validatePasswordStrength,
} from "../../sdk";
import { copyText, dashboardApi } from "../api";
import {
  activeModal,
  billing,
  hasUpdate,
  isNetworkFailure,
  logsText,
  nodes,
  notify,
  refreshBootstrap,
  settings,
  subUrl,
  user,
} from "../state";
import { formVal, maskSubUrl } from "./modalHelpers";

export function SettingsBody({ onClose }: { onClose: () => void }) {
  const [upd, setUpd] = useState({ status: "", latest: "", changelog: "", has: false, upgrading: false, domainMsg: "" });
  const { busy, run } = useAsyncAction();
  const pollTimer = useRef<number | null>(null);
  const alive = useRef(true);

  const masterVer = settings.value.version || APP_VERSION;
  const remoteHosts = Object.values(billing.value?.hosts || {}).filter((h) => !h.local);
  const syncedCount = remoteHosts.filter((h) => h.agent_upgrade_status === "up_to_date").length;
  const hasSyncing = remoteHosts.some((h) => h.agent_upgrade_status === "syncing");

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      if (pollTimer.current != null) window.clearTimeout(pollTimer.current);
    };
  }, []);

  useEffect(() => {
    if (!hasSyncing) return;
    const t = window.setInterval(() => {
      if (alive.current) void refreshBootstrap(true);
    }, 5000);
    return () => window.clearInterval(t);
  }, [hasSyncing]);

  const checkUpd = () => void run(async () => {
    try {
      const res = await dashboardApi.checkUpdate();
      hasUpdate.value = Boolean(res.has_update);
      setUpd((u) => ({ ...u, latest: res.latest_version || "", changelog: res.changelog || "", has: Boolean(res.has_update), status: res.has_update ? `发现新版本 ${res.latest_version}` : "当前已是最新版本" }));
    } catch (err) { setUpd((u) => ({ ...u, status: `检查失败：${err instanceof Error ? err.message : String(err)}` })); }
  });

  const pollUpgrade = (jobId: string, attempt: number) => {
    if (!alive.current) return;
    if (attempt > 60) {
      setUpd((u) => ({ ...u, upgrading: false, status: "升级耗时较长，请稍后手动刷新页面确认版本。" }));
      return;
    }
    const delay = attempt === 0 ? 300 : 1500;
    pollTimer.current = window.setTimeout(async () => {
      if (!alive.current) return;
      try {
        const st = await dashboardApi.getUpgradeStatus(jobId);
        if (!alive.current) return;
        if (st.status === "succeeded") {
          setUpd((u) => ({ ...u, upgrading: false, has: false, status: `升级完成${st.version ? ` (${st.version})` : ""}，正在刷新页面...` }));
          pollTimer.current = window.setTimeout(() => {
            if (alive.current) window.location?.reload?.();
          }, 1200);
          return;
        }
        if (st.status === "failed" || st.status === "rolled_back") {
          const detail = st.error ? `：${st.error}` : "";
          setUpd((u) => ({ ...u, upgrading: false, status: `升级失败${detail}` }));
          return;
        }
      } catch {
        // Service may briefly disconnect while admin.service restarts; continue polling.
      }
      if (attempt >= 5 && alive.current) {
        setUpd((u) => ({ ...u, status: `正在下载校验并平滑重启服务（已等待 ${Math.round(attempt * 1.5)} 秒）...` }));
      }
      pollUpgrade(jobId, attempt + 1);
    }, delay);
  };

  const upgrade = () => void run(async () => {
    setUpd((u) => ({ ...u, upgrading: true, status: "正在下载校验并平滑重启..." }));
    try {
      const res = await dashboardApi.performUpgrade(upd.latest || "latest");
      if (!res?.ok) {
        setUpd((u) => ({ ...u, upgrading: false, status: `升级失败：${res?.error || "未能启动升级任务"}` }));
        return;
      }
      if (res.job_id) {
        pollUpgrade(res.job_id, 0);
      } else {
        setUpd((u) => ({ ...u, upgrading: false, status: "升级已触发，请稍候片刻刷新页面。" }));
      }
    } catch (err) { setUpd((u) => ({ ...u, upgrading: false, status: `升级失败：${err instanceof Error ? err.message : String(err)}` })); }
  });

  const saveDomain = (e: Event) => {
    e.preventDefault();
    const domain = formVal(e, "domain").trim();
    void run(async () => {
      try {
        await dashboardApi.postDomainChange(domain);
        setUpd((u) => ({ ...u, domainMsg: "域名已更新并重载 Caddy" }));
        await refreshBootstrap();
      } catch (err) { setUpd((u) => ({ ...u, domainMsg: `更新失败：${err instanceof Error ? err.message : String(err)}` })); }
    });
  };

  return (
    <>
      <div class="card-subtle">
        <div class="banner-row">
          <div><strong>系统版本</strong> <span class="version-tag mono num" id="current-version-tag">{masterVer}</span></div>
          <button class="btn tiny" type="button" id="btn-check-update" disabled={busy || upd.upgrading} onClick={checkUpd}>检查更新</button>
        </div>
        {upd.status && <div class="small muted" style="margin-top:6px">{upd.status}</div>}
        {upd.has && (
          <div style="margin-top:10px">
            {upd.changelog && <div class="small muted" style="margin-bottom:8px">{upd.changelog}</div>}
            <button class="btn tiny primary" type="button" disabled={busy || upd.upgrading} onClick={upgrade}>立即更新到 {upd.latest}</button>
            {remoteHosts.length > 0 && (
              <div class="small muted" style="margin-top:6px">更新主控后，支持自动同步的远端节点将自动跟进升级。</div>
            )}
          </div>
        )}
        {remoteHosts.length > 0 && (
          <div id="fleet-version-sync" style="margin-top:12px;padding-top:10px;border-top:1px solid var(--border-subtle,rgba(0,0,0,0.08))">
            <div class="small" style="font-weight:600;margin-bottom:6px">
              节点版本同步（{syncedCount}/{remoteHosts.length} 已同步至 {masterVer}）
            </div>
            {remoteHosts.map((h) => (
              <div key={h.host} class="banner-row small" style="margin-top:6px;gap:8px;align-items:center">
                <div style="min-width:0;flex:1">
                  <span style="font-weight:500">{h.name || h.host}</span>
                  {" "}
                  <span class="mono muted">{h.agent_version || "未知"}</span>
                  <div class={`small ${h.agent_upgrade_status === "failed" ? "text-bad" : h.agent_upgrade_status === "manual_upgrade_needed" ? "text-warn" : "muted"}`}>
                    {h.agent_upgrade_status === "up_to_date"
                      ? "已同步"
                      : h.agent_upgrade_status === "syncing"
                        ? "自动同步中..."
                        : h.agent_upgrade_status === "failed"
                          ? `同步失败：${h.agent_upgrade_error || "未知错误"}`
                          : h.agent_upgrade_status === "manual_upgrade_needed"
                            ? "旧版需一次性过桥升级，之后随面板自动同步"
                            : "离线 / 未接入"}
                  </div>
                </div>
                {h.agent_upgrade_status === "manual_upgrade_needed" && (
                  <button
                    class="btn tiny"
                    type="button"
                    onClick={() => { activeModal.value = { kind: "attach-agent", host: h.host, nodeName: h.name || h.host }; }}
                  >
                    一次性升级
                  </button>
                )}
                {h.agent_upgrade_status === "failed" && (
                  <button
                    class="btn tiny"
                    type="button"
                    onClick={() => { activeModal.value = { kind: "attach-agent", host: h.host, nodeName: h.name || h.host }; }}
                  >
                    过桥升级
                  </button>
                )}
              </div>
            ))}
          </div>
        )}
      </div>
      <form class="card-subtle" id="custom-domain-form" noValidate onSubmit={saveDomain}>
        <div class="field" style="margin-bottom:8px">
          <label for="custom-domain-input">面板域名</label>
          <input id="custom-domain-input" name="domain" type="text" autocomplete="off" defaultValue={settings.value.domain || ""} placeholder="vpn.example.com" />
        </div>
        <div class="banner-row">
          <span class="small muted">{upd.domainMsg}</span>
          <button class="btn tiny primary" type="submit" disabled={busy}>绑定域名</button>
        </div>
      </form>
      <div class="dialog-actions"><button class="btn tiny primary" type="button" onClick={onClose}>完成</button></div>
    </>
  );
}

export function AccountBody({ onClose }: { onClose: () => void }) {
  const [newPass, setNewPass] = useState("");
  const [loginLocked, setLoginLocked] = useState(true);
  const [msg, setMsg] = useState({ err: "", doneUser: "" });
  const { busy, run } = useAsyncAction();
  const score = newPass ? validatePasswordStrength(newPass).score : 0;

  const submit = (e: Event) => {
    e.preventDefault();
    const current = formVal(e, "current");
    const username = formVal(e, "new_login").trim();
    const confirm = formVal(e, "confirm");
    if (!current) return setMsg({ err: "请输入当前密码", doneUser: "" });
    if (username && !isValidUsername(username)) return setMsg({ err: "用户名仅支持字母、数字及 _ . -", doneUser: "" });
    if (newPass && newPass.length < 6) return setMsg({ err: "新密码至少 6 位", doneUser: "" });
    if (newPass && newPass !== confirm) return setMsg({ err: "两次输入的新密码不一致", doneUser: "" });

    void run(async () => {
      setMsg({ err: "", doneUser: "" });
      try {
        await dashboardApi.postPasswordChange({ current, username, new: newPass, confirm });
        setMsg({ err: "", doneUser: username || user.value });
      } catch (err) { setMsg({ err: err instanceof Error ? err.message : String(err), doneUser: "" }); }
    });
  };

  if (msg.doneUser) {
    return (
      <div class="card-subtle" style="text-align:center">
        <strong style="font-size:15px">凭据已更新</strong>
        <p class="small muted">新账号：{msg.doneUser}，请刷新页面使用新凭据重新登录。</p>
        <button class="btn primary" type="button" onClick={() => window.location.reload()}>立即重新登录</button>
      </div>
    );
  }

  return (
    <form id="settings-cred-form" noValidate autocomplete="off" onSubmit={submit}>
      <div class="field"><label for="settings-curr-pass">当前密码</label><SecretInput id="settings-curr-pass" name="current" autocomplete="current-password" required /></div>
      <div class="field">
        <label for="settings-new-pass"><span>新密码</span><span class="small muted">至少 6 位</span></label>
        <SecretInput id="settings-new-pass" name="new" autocomplete="new-password" minLength={6} value={newPass} onInput={setNewPass} />
        {newPass && <div class="strength-bar" aria-hidden="true">{[1, 2, 3, 4].map((i) => <div key={i} class={`strength-seg ${score >= i ? `s${score}` : ""}`} />)}</div>}
      </div>
      <div class="field"><label for="settings-confirm-pass">确认新密码</label><SecretInput id="settings-confirm-pass" name="confirm" autocomplete="new-password" /></div>
      <div class="field">
        <label for="settings-new-login">新用户名（选填，留空不变）</label>
        <input
          id="settings-new-login"
          name="new_login"
          type="text"
          autocomplete="off"
          autocapitalize="none"
          spellcheck={false}
          data-1p-ignore="true"
          data-lpignore="true"
          readOnly={loginLocked}
          onFocus={() => setLoginLocked(false)}
          placeholder={user.value}
        />
      </div>
      {msg.err && <div class="small text-bad" role="status" style="margin-bottom:8px">{msg.err}</div>}
      <div class="dialog-actions">
        <button class="btn tiny" type="button" onClick={onClose}>取消</button>
        <button class="btn tiny primary" type="submit" disabled={busy}>{busy ? "保存中..." : "保存修改"}</button>
      </div>
    </form>
  );
}

export function BackupBody({ mode, fileText, onClose }: { mode: "export" | "import"; fileText?: string; onClose: () => void }) {
  const [errMsg, setErrMsg] = useState("");
  const { busy, run } = useAsyncAction();

  const submit = (e: Event) => {
    e.preventDefault();
    const pass = formVal(e, "pass");
    const confirm = formVal(e, "confirm");
    if (pass.length < 10) return setErrMsg("备份口令至少 10 位");
    if (mode === "export" && pass !== confirm) return setErrMsg("两次输入的口令不一致");
    void run(async () => {
      setErrMsg("");
      try {
        if (mode === "export") {
          const env = await encryptBackupPayload(await dashboardApi.getBackup(), pass);
          const a = document.createElement("a");
          a.href = URL.createObjectURL(new Blob([JSON.stringify(env, null, 2)], { type: "application/json" }));
          a.download = `ownline-backup-${new Date().toISOString().slice(0, 10)}.json`;
          a.click();
          URL.revokeObjectURL(a.href);
          notify("加密备份文件已导出");
        } else {
          const parsed = JSON.parse(fileText || "{}");
          const payload = (isEncryptedBackupEnvelope(parsed) ? await decryptBackupPayload(parsed, pass) : parsed) as Record<string, unknown>;
          await dashboardApi.postRestore(payload);
          notify("备份已恢复");
          await refreshBootstrap();
        }
        onClose();
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        if (mode === "import" && isNetworkFailure(err)) {
          notify("连接中断：恢复可能已完成，已刷新确认");
          await refreshBootstrap().catch(() => {});
          onClose();
          return;
        }
        setErrMsg(msg);
      }
    });
  };

  return (
    <form id="backup-password-form" noValidate onSubmit={submit} autocomplete="off">
      <div class="field"><label for="backup-password">备份口令</label><SecretInput id="backup-password" name="pass" autocomplete="new-password" minLength={10} required /></div>
      {mode === "export" && <div class="field"><label for="backup-confirm">确认备份口令</label><SecretInput id="backup-confirm" name="confirm" autocomplete="new-password" required /></div>}
      {errMsg && <div class="small text-bad" role="status" style="margin-bottom:8px">{errMsg}</div>}
      <div class="dialog-actions">
        <button class="btn tiny" type="button" onClick={onClose}>取消</button>
        <button class="btn tiny primary" type="submit" disabled={busy}>{busy ? "处理中..." : mode === "export" ? "加密导出" : "解密恢复"}</button>
      </div>
    </form>
  );
}

export function FeedbackBody({ onClose }: { onClose: () => void }) {
  const [msg, setMsg] = useState("");
  const [sent, setSent] = useState(false);
  const { busy, run } = useAsyncAction();
  const diag = sanitizeAiPromptText(redactLog(`version=${settings.value.version || "unknown"} nodes=${nodes.value.length}\n${logsText.value.slice(-800)}`), [], { ensureGuard: true });

  const submit = (e: Event) => {
    e.preventDefault();
    const contact = formVal(e, "contact").trim();
    void run(async () => {
      try {
        await dashboardApi.postFeedback({ message: sanitizeAiPromptText(redactLog(msg.trim())), contact, diagnostics: diag });
        setSent(true);
        notify("脱敏诊断反馈已发送");
      } catch (err) { notify(`发送失败：${err instanceof Error ? err.message : String(err)}`); }
    });
  };

  if (sent) {
    return (
      <div class="card-subtle" style="text-align:center">
        <strong>感谢反馈</strong><p class="small muted">脱敏后的现场诊断已记录。</p>
        <button class="btn tiny primary" type="button" onClick={onClose}>完成</button>
      </div>
    );
  }

  return (
    <form onSubmit={submit}>
      <div class="field">
        <label for="feedback-message"><span>问题描述（选填）</span><span class="small muted num">{msg.length}/2000</span></label>
        <textarea id="feedback-message" rows={3} maxLength={2000} value={msg} placeholder="描述遇到的问题或建议" onInput={(e) => setMsg((e.target as HTMLTextAreaElement).value)} />
      </div>
      <div class="field"><label for="feedback-contact">联系方式（选填）</label><input id="feedback-contact" name="contact" type="text" maxLength={128} placeholder="邮箱 / Telegram / 微信" /></div>
      <details style="margin-bottom:10px"><summary class="small muted" style="cursor:pointer">查看自动附带的脱敏诊断指纹</summary><pre class="log-pre" style="margin-top:8px;max-height:120px">{diag}</pre></details>
      <div class="dialog-actions">
        <button class="btn tiny" type="button" onClick={() => void copyText(`${msg}\n\n${diag}`).then((ok) => notify(ok ? "脱敏报告已复制" : "请手动复制"))}><Icon name="copy" size={13} /><span>复制报告</span></button>
        <button class="btn tiny primary" type="submit" disabled={busy}>{busy ? "发送中..." : "发送反馈"}</button>
      </div>
    </form>
  );
}

export function LegacySubscription() {
  const [expanded, setExpanded] = useState(false);
  return (
    <details class="legacy-sub" onToggle={e => setExpanded(e.currentTarget.open)}>
      <summary>通用订阅 · 其他客户端</summary>
      {expanded && subUrl.value && (
        <>
          <img class="qr-img" src={`/api/qr?url=${encodeURIComponent(subUrl.value)}`} alt="通用订阅二维码" />
          <div class="copy-box">{maskSubUrl(subUrl.value)}</div>
        </>
      )}
      <div class="dialog-actions">
        <button class="btn primary" id="btn-copy-sub" type="button" onClick={() => void copyText(subUrl.value).then((ok) => notify(ok ? "链接已复制" : "请手动复制"))}>
          <Icon name="copy" size={15} />
          <span>复制链接</span>
        </button>
      </div>
    </details>
  );
}
