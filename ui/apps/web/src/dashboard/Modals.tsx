import { useEffect, useRef, useState } from "preact/hooks";
import { Icon, SecretInput, useAsyncAction } from "@ownline/ui-kit";
import {
  decryptBackupPayload,
  encryptBackupPayload,
  isEncryptedBackupEnvelope,
  isValidUsername,
  parseWebshareProxy,
  redactLog,
  sanitizeAiPromptText,
  utf8ToBase64,
  validatePasswordStrength,
} from "@ownline/core-sdk";
import { copyText, dashboardApi } from "./api";
import { Sheet } from "./Sheet";
import { DevicePairing } from "./DevicePairing";
import {
  activeModal,
  hasUpdate,
  isNetworkFailure,
  logsText,
  nodes,
  notify,
  refreshBootstrap,
  serverViews,
  settings,
  subUrl,
  user,
  waitForConfirmed,
} from "./state";

const formVal = (e: Event, k: string) => String(new FormData(e.currentTarget as HTMLFormElement).get(k) || "");
const syncApplied = (mode: unknown) => mode === "applied_local" || mode === "applied_remote";

function isIosClient(): boolean {
  if (typeof navigator === "undefined") return false;
  return /iPhone|iPad|iPod/i.test(navigator.userAgent || "");
}

function maskSubUrl(url: string): string {
  if (!url) return "订阅链接未就绪";
  return url.replace(/(\/s\/)([^/?#]+)/, "$1••••••••");
}

function ClientHubBody({ onClose }: { onClose: () => void }) {
  const [revealUrl, setRevealUrl] = useState(false);
  const url = subUrl.value;
  const ios = isIosClient();
  const links = url
    ? ios
      ? [
          { href: `shadowrocket://add/sub://${utf8ToBase64(url)}?remark=${encodeURIComponent("OwnLine")}`, icon: "/assets/icons/shadowrocket.svg", label: "导入 Shadowrocket", primary: true },
          { href: `flclash://install-config?url=${encodeURIComponent(`${url}?format=clash`)}`, icon: "/assets/icons/flclash.svg", label: "导入 FL Clash", primary: false },
          { href: `clash://install-config?url=${encodeURIComponent(`${url}?format=clash`)}`, icon: "/assets/icons/clash.svg", label: "导入 Clash / Mihomo", primary: false },
        ]
      : [
          { href: `flclash://install-config?url=${encodeURIComponent(`${url}?format=clash`)}`, icon: "/assets/icons/flclash.svg", label: "导入 FL Clash", primary: true },
          { href: `clash://install-config?url=${encodeURIComponent(`${url}?format=clash`)}`, icon: "/assets/icons/clash.svg", label: "导入 Clash / Mihomo", primary: false },
          { href: `shadowrocket://add/sub://${utf8ToBase64(url)}?remark=${encodeURIComponent("OwnLine")}`, icon: "/assets/icons/shadowrocket.svg", label: "导入 Shadowrocket", primary: false },
        ]
    : [];

  const rotateSub = () => {
    activeModal.value = {
      kind: "confirm",
      title: "重置订阅链接令牌",
      message: "重置后旧订阅链接将立即失效，所有设备需要重新导入新链接。确认重置？",
      confirmLabel: "确认重置",
      danger: true,
      onConfirm: async () => {
        await dashboardApi.postRotate();
        notify("订阅令牌已轮换");
        await refreshBootstrap();
      },
    };
  };

  return (
    <>
      <div class="sub-mask-row">
        <div class="copy-box" style="flex:1">{revealUrl ? url || "订阅链接未就绪" : maskSubUrl(url)}</div>
        {url && (
          <button
            class="btn tiny"
            type="button"
            aria-pressed={revealUrl}
            onClick={() => setRevealUrl((v) => !v)}
          >
            <Icon name={revealUrl ? "eye-off" : "eye"} size={13} />
            <span>{revealUrl ? "隐藏" : "显示"}</span>
          </button>
        )}
      </div>
      <div class="node-actions">
        {links.map((l) => (
          <a key={l.label} class={`btn${l.primary ? " primary" : ""}`} href={l.href}>
            <img src={l.icon} width={16} height={16} alt="" aria-hidden="true" />
            <span>{l.label}</span>
          </a>
        ))}
        <button class="btn" type="button" onClick={() => void copyText(url).then((ok) => notify(ok ? "订阅链接已复制" : "请手动复制"))}>
          <Icon name="copy" size={14} /><span>复制通用订阅</span>
        </button>
      </div>
      <details class="card-subtle">
        <summary class="small" style="cursor:pointer;font-weight:600">防 DNS / WebRTC 泄漏建议</summary>
        <p class="small muted" style="margin:6px 0 0">客户端请开启 TUN / 远程 DNS 解析（Fake-IP 或 DoH），避免本地明文 DNS 泄漏。</p>
      </details>
      <details class="card-subtle">
        <summary class="small muted" style="cursor:pointer;font-weight:500">高级：订阅链接泄露或重置</summary>
        <p class="small muted" style="margin:6px 0 10px">重置令牌后，旧订阅链接将立即失效，所有已连接设备需要重新导入。</p>
        <button class="btn tiny danger" type="button" onClick={rotateSub}>重置订阅令牌</button>
      </details>
      <div class="dialog-actions">
        <button class="btn tiny primary" type="button" onClick={onClose}>完成</button>
      </div>
    </>
  );
}

function RelayBody({ nodeName, onClose }: { nodeName: string; onClose: () => void }) {
  const servers = serverViews.value;
  const cur = servers.find((s) => s.primary.name === nodeName)?.primary || nodes.value.find((n) => n.name === nodeName);
  const candidates = servers.map((s) => s.primary).filter((n) => n.name !== nodeName && n.host !== cur?.host && n.enabled && n.role === "exit" && n.type !== "hysteria2");
  const { busy, run } = useAsyncAction();

  const onSave = (e: Event) => {
    e.preventDefault();
    const target = formVal(e, "target");
    if (!target) return;
    void run(async () => {
      try {
        const result = cur?.landing?.host
          ? await dashboardApi.postRelaySwitch(nodeName, target)
          : await dashboardApi.postRelayBind(nodeName, target);
        notify(syncApplied(result.config_sync) ? `${nodeName} 已绑定落地 ${target}` : "绑定已保存，远端仍需手动应用");
        await refreshBootstrap();
        onClose();
      } catch (err) {
        notify(`保存路由失败：${err instanceof Error ? err.message : String(err)}`);
      }
    });
  };

  const unbind = () => void run(async () => {
    try {
      const result = await dashboardApi.postRelayUnbind(nodeName);
      notify(syncApplied(result.config_sync) ? `${nodeName} 已解绑中转` : "解绑已保存，远端仍需手动应用");
      await refreshBootstrap();
      onClose();
    } catch (err) {
      notify(`解绑失败：${err instanceof Error ? err.message : String(err)}`);
    }
  });

  return (
    <form onSubmit={onSave}>
      <div class="field">
        <label for="relay-target-select">选择落地出口节点</label>
        <select id="relay-target-select" name="target" defaultValue={candidates.find((n) => n.host === cur?.landing?.host)?.name || candidates[0]?.name || ""}>
          {candidates.map((c) => <option key={c.name} value={c.name}>{c.name} ({c.host || c.ip || ""})</option>)}
        </select>
      </div>
      <div class="dialog-actions">
        {cur?.landing?.host && <button class="btn tiny danger" type="button" disabled={busy} onClick={unbind}>解除绑定</button>}
        <button class="btn tiny" type="button" onClick={onClose}>取消</button>
        <button class="btn tiny primary" type="submit" disabled={busy || !candidates.length}>保存路由</button>
      </div>
    </form>
  );
}

function IspBody({ nodeName, onClose }: { nodeName: string; onClose: () => void }) {
  const [raw, setRaw] = useState("");
  const { busy, run } = useAsyncAction();
  const curView = serverViews.value.find((s) => s.primary.name === nodeName);
  const curIsp = curView?.isp || nodes.value.find((n) => n.name === nodeName)?.isp || null;
  const parsed = parseWebshareProxy(raw);

  const save = (e: Event) => {
    e.preventDefault();
    if (!parsed) return notify("请粘贴有效的 SOCKS5 / HTTP 住宅代理地址");
    void run(async () => {
      try {
        const res = await dashboardApi.postEditNode({ name: nodeName, isp: parsed });
        notify(
          syncApplied(res.config_sync)
            ? `已为 ${nodeName} 切换并生效家宽出口`
            : `已保存 ${nodeName} 的家宽配置，但远端尚未应用：${String(res.config_sync_reason || "请登录该节点手动应用")}`,
        );
        await refreshBootstrap();
        onClose();
      } catch (err) {
        if (isNetworkFailure(err)) {
          const applied = await waitForConfirmed(() => {
            const cur = nodes.value.find((n) => n.name === nodeName);
            return Boolean(
              cur?.isp &&
                cur.isp.server === parsed.server &&
                (cur.isp.server_port || 0) === (parsed.server_port || 0),
            );
          });
          if (applied) {
            notify(`已为 ${nodeName} 切换并生效家宽出口（连接重建后已确认）`);
            onClose();
            return;
          }
        }
        notify(`保存失败：${err instanceof Error ? err.message : String(err)}`);
      }
    });
  };

  const clearIsp = () => void run(async () => {
    try {
      const res = await dashboardApi.postEditNode({ name: nodeName, isp: null });
      notify(
        syncApplied(res.config_sync)
          ? `已移除 ${nodeName} 家宽挂载并重载生效`
          : `已移除 ${nodeName} 家宽挂载，但远端尚未应用`,
      );
      await refreshBootstrap();
      onClose();
    } catch (err) {
      if (isNetworkFailure(err)) {
        const applied = await waitForConfirmed(() => {
          const cur = nodes.value.find((n) => n.name === nodeName);
          return !cur?.isp;
        });
        if (applied) {
          notify(`已移除 ${nodeName} 家宽挂载并重载生效（连接重建后已确认）`);
          onClose();
          return;
        }
      }
      notify(`移除失败：${err instanceof Error ? err.message : String(err)}`);
    }
  });

  return (
    <form onSubmit={save}>
      {curIsp?.server && (
        <div class="card-subtle small mono" style="margin-bottom:10px">
          当前已挂载：{(curIsp.type || "socks").toUpperCase()} · {curIsp.server}
          {curIsp.server_port ? `:${curIsp.server_port}` : ""}
          {curIsp.username ? ` · ${curIsp.username}` : ""}
        </div>
      )}
      <div class="field">
        <label for="isp-raw-input">粘贴代理字符串（支持 host:port:user:pass / socks5:// / curl）</label>
        <textarea id="isp-raw-input" rows={3} value={raw} placeholder="socks5://user:pass@198.51.100.10:1080" onInput={(e) => setRaw(e.currentTarget.value)} />
      </div>
      {parsed && <div class="card-subtle small mono">协议: {parsed.type} · 地址: {parsed.server}:{parsed.server_port}{parsed.username ? ` · 用户: ${parsed.username}` : ""}</div>}
      <div class="dialog-actions">
        <button class="btn tiny danger" type="button" disabled={busy} onClick={clearIsp}>清除家宽</button>
        <button class="btn tiny" type="button" onClick={onClose}>取消</button>
        <button class="btn tiny primary" type="submit" disabled={busy || !parsed}>挂载保存</button>
      </div>
    </form>
  );
}

function SettingsBody({ onClose }: { onClose: () => void }) {
  const [upd, setUpd] = useState({ status: "", latest: "", changelog: "", has: false, upgrading: false, domainMsg: "" });
  const { busy, run } = useAsyncAction();
  const pollTimer = useRef<number | null>(null);
  const alive = useRef(true);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      if (pollTimer.current != null) window.clearTimeout(pollTimer.current);
    };
  }, []);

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
          <div><strong>系统版本</strong> <span class="version-tag mono num" id="current-version-tag">{settings.value.version || "v1.3.11"}</span></div>
          <button class="btn tiny" type="button" id="btn-check-update" disabled={busy || upd.upgrading} onClick={checkUpd}>检查更新</button>
        </div>
        {upd.status && <div class="small muted" style="margin-top:6px">{upd.status}</div>}
        {upd.has && (
          <div style="margin-top:10px">
            {upd.changelog && <div class="small muted" style="margin-bottom:8px">{upd.changelog}</div>}
            <button class="btn tiny primary" type="button" disabled={busy || upd.upgrading} onClick={upgrade}>立即更新到 {upd.latest}</button>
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

function AccountBody({ onClose }: { onClose: () => void }) {
  const [newPass, setNewPass] = useState("");
  const [msg, setMsg] = useState({ err: "", doneUser: "" });
  const { busy, run } = useAsyncAction();
  const score = newPass ? validatePasswordStrength(newPass).score : 0;

  const submit = (e: Event) => {
    e.preventDefault();
    const current = formVal(e, "current");
    const username = formVal(e, "username").trim();
    const confirm = formVal(e, "confirm");
    if (!current) return setMsg({ err: "请输入当前密码", doneUser: "" });
    if (username && !isValidUsername(username)) return setMsg({ err: "用户名仅支持字母、数字及 _ . -", doneUser: "" });
    if (newPass && newPass.length < 12) return setMsg({ err: "新密码至少 12 位", doneUser: "" });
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
      <div class="field"><label for="settings-username">新用户名（选填，留空不变）</label><input id="settings-username" name="username" type="text" autocomplete="off" placeholder={user.value} /></div>
      <div class="field">
        <label for="settings-new-pass"><span>新密码</span><span class="small muted">至少 12 位</span></label>
        <SecretInput id="settings-new-pass" name="new" autocomplete="new-password" minLength={12} value={newPass} onInput={setNewPass} />
        {newPass && <div class="strength-bar" aria-hidden="true">{[1, 2, 3, 4].map((i) => <div key={i} class={`strength-seg ${score >= i ? `s${score}` : ""}`} />)}</div>}
      </div>
      <div class="field"><label for="settings-confirm-pass">确认新密码</label><SecretInput id="settings-confirm-pass" name="confirm" autocomplete="new-password" /></div>
      {msg.err && <div class="small text-bad" role="status" style="margin-bottom:8px">{msg.err}</div>}
      <div class="dialog-actions">
        <button class="btn tiny" type="button" onClick={onClose}>取消</button>
        <button class="btn tiny primary" type="submit" disabled={busy}>{busy ? "保存中..." : "保存修改"}</button>
      </div>
    </form>
  );
}

function BackupBody({ mode, fileText, onClose }: { mode: "export" | "import"; fileText?: string; onClose: () => void }) {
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
        if (mode === "import" && /failed to fetch|networkerror|load failed|network request failed|network error/i.test(msg)) {
          notify("连接中断：恢复可能已完成，已刷新确认");
          try {
            await refreshBootstrap();
          } catch {
            // bootstrap refresh will retry on next live sync
          }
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

function FeedbackBody({ onClose }: { onClose: () => void }) {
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
        <textarea id="feedback-message" rows={3} maxLength={2000} value={msg} placeholder="描述遇到的问题或建议" onInput={(e) => setMsg(e.currentTarget.value)} />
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

function LegacySubscription() {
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

export function Modals() {
  const m = activeModal.value;
  const close = () => { activeModal.value = null; };
  const { busy, run } = useAsyncAction();

  return (
    <>
      <Sheet id="client-hub-dialog" title="连接本机客户端" icon="zap" open={m?.kind === "client-hub"} onClose={close}><ClientHubBody onClose={close} /></Sheet>
      <Sheet id="qr-dialog" title="订阅与二维码" icon="qr" open={m?.kind === "qr"} onClose={close}>
        {m?.kind === "qr" && <DevicePairing key={m.deviceId || "list"} initialId={m.deviceId} />}
        <LegacySubscription />
      </Sheet>
      <Sheet id="relay-dialog" title={m?.kind === "relay" ? `中转路由 · ${m.nodeName}` : "中转路由"} icon="globe" open={m?.kind === "relay"} onClose={close}>{m?.kind === "relay" && <RelayBody nodeName={m.nodeName} onClose={close} />}</Sheet>
      <Sheet id="isp-dialog" title={m?.kind === "isp" ? `挂载家宽 · ${m.nodeName}` : "挂载家宽"} icon="home" open={m?.kind === "isp"} onClose={close}>{m?.kind === "isp" && <IspBody nodeName={m.nodeName} onClose={close} />}</Sheet>
      <Sheet id="settings-dialog" title="偏好设置与更新" icon="settings" open={m?.kind === "settings"} onClose={close}><SettingsBody onClose={close} /></Sheet>
      <Sheet id="account-dialog" title="账户与安全" icon="lock" open={m?.kind === "account"} onClose={close}><AccountBody onClose={close} /></Sheet>
      <Sheet id="backup-dialog" title={m?.kind === "backup" && m.mode === "import" ? "解密恢复备份" : "备份加密口令"} icon="hard-drive" open={m?.kind === "backup"} onClose={close}>{m?.kind === "backup" && <BackupBody mode={m.mode} fileText={m.fileText} onClose={close} />}</Sheet>
      <Sheet id="feedback-dialog" title="反馈与诊断" icon="message-square" open={m?.kind === "feedback"} onClose={close}><FeedbackBody onClose={close} /></Sheet>
      <Sheet id="confirm-dialog" title={m?.kind === "confirm" ? m.title : "确认操作"} icon="alert" open={m?.kind === "confirm"} onClose={close}>
        {m?.kind === "confirm" && (
          <>
            <p class="small muted" style="margin:0;overflow-wrap:anywhere;white-space:pre-line">{m.message}</p>
            <div class="dialog-actions">
              <button class="btn tiny" type="button" disabled={busy} onClick={close}>取消</button>
              <button class={`btn tiny ${m.danger ? "danger" : "primary"}`} type="button" disabled={busy} onClick={() => void run(async () => {
                try { await m.onConfirm(); } catch (err) { notify(`操作失败：${err instanceof Error ? err.message : String(err)}`); } finally { close(); }
              })}>{busy ? "执行中..." : m.confirmLabel}</button>
            </div>
          </>
        )}
      </Sheet>
    </>
  );
}
