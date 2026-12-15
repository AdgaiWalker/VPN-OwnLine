import { useEffect, useRef, useState } from "preact/hooks";
import type { ComponentChildren } from "preact";
import { Icon } from "@ownline/ui-kit";
import type { IconName } from "@ownline/ui-kit";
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
import {
  activeModal,
  hasUpdate,
  logsText,
  nodes,
  notify,
  refreshBootstrap,
  settings,
  subUrl,
  user,
} from "./state";

function Sheet({
  id,
  title,
  icon,
  open,
  onClose,
  children,
}: {
  id: string;
  title: string;
  icon: IconName;
  open: boolean;
  onClose: () => void;
  children: ComponentChildren;
}) {
  const ref = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    const dlg = ref.current;
    if (!dlg) return;
    if (open) {
      if (!dlg.open) {
        if (typeof dlg.showModal === "function") dlg.showModal();
        else dlg.setAttribute("open", "");
      }
    } else if (dlg.open) {
      if (typeof dlg.close === "function") dlg.close();
      else dlg.removeAttribute("open");
    }
  }, [open]);

  if (!open) return null;

  return (
    <dialog
      ref={ref}
      id={id}
      class="sheet"
      aria-labelledby={`${id}-title`}
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
      onClick={(e) => {
        if (e.target === ref.current) onClose();
      }}
    >
      <div class="sheet-inner">
        <div class="sheet-head">
          <h2 class="sheet-title" id={`${id}-title`}>
            <Icon name={icon} size={17} />
            <span>{title}</span>
          </h2>
          <button class="sheet-close" type="button" aria-label="关闭" onClick={onClose}>
            <Icon name="x" size={14} />
          </button>
        </div>
        {children}
      </div>
    </dialog>
  );
}

function ClientHubBody({ onClose }: { onClose: () => void }) {
  const url = subUrl.value;
  const srLink = url ? `shadowrocket://add/sub://${utf8ToBase64(url)}?remark=${encodeURIComponent("OwnLine")}` : "";
  const clashLink = url ? `clash://install-config?url=${encodeURIComponent(`${url}?format=clash`)}` : "";
  const flClashLink = url ? `flclash://install-config?url=${encodeURIComponent(`${url}?format=clash`)}` : "";

  function rotateSub() {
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
  }

  return (
    <>
      <div class="copy-box">{url || "订阅链接未就绪"}</div>
      <div class="node-actions">
        {srLink && (
          <a class="btn primary" href={srLink}>
            <img src="/assets/icons/shadowrocket.svg" width={16} height={16} alt="" aria-hidden="true" />
            <span>导入 Shadowrocket</span>
          </a>
        )}
        {clashLink && (
          <a class="btn" href={clashLink}>
            <img src="/assets/icons/clash.svg" width={16} height={16} alt="" aria-hidden="true" />
            <span>导入 Clash / Mihomo</span>
          </a>
        )}
        {flClashLink && (
          <a class="btn" href={flClashLink}>
            <img src="/assets/icons/flclash.svg" width={16} height={16} alt="" aria-hidden="true" />
            <span>导入 FL Clash</span>
          </a>
        )}
        <button
          class="btn"
          type="button"
          onClick={() => void copyText(url).then((ok) => notify(ok ? "订阅链接已复制" : "请手动复制"))}
        >
          <Icon name="copy" size={14} />
          <span>复制通用订阅</span>
        </button>
      </div>
      <details class="card-subtle">
        <summary class="small" style="cursor:pointer;font-weight:600">
          防 DNS / WebRTC 泄漏建议
        </summary>
        <p class="small muted" style="margin:6px 0 0">
          客户端请开启 TUN / 远程 DNS 解析（Fake-IP 或 DoH），避免本地明文 DNS 泄漏；多节点切换后若旧连接残留，请短暂重连。
        </p>
      </details>
      <div class="dialog-actions">
        <button class="btn tiny danger" type="button" onClick={rotateSub}>
          重置订阅令牌
        </button>
        <button class="btn tiny" type="button" onClick={onClose}>
          完成
        </button>
      </div>
    </>
  );
}

function RelayBody({ nodeName, onClose }: { nodeName: string; onClose: () => void }) {
  const list = nodes.value;
  const cur = list.find((n) => n.name === nodeName);
  const candidates = list.filter((n) => n.name !== nodeName);
  const [target, setTarget] = useState(cur?.landing?.host || candidates[0]?.name || "");
  const [busy, setBusy] = useState(false);

  async function bind(e: Event) {
    e.preventDefault();
    if (!target) return;
    setBusy(true);
    try {
      if (cur?.landing?.host && cur.landing.host !== target) {
        await dashboardApi.postRelaySwitch(nodeName, target);
        notify(`${nodeName} 已切换落地至 ${target}`);
      } else {
        await dashboardApi.postRelayBind(nodeName, target);
        notify(`${nodeName} 已绑定落地 ${target}`);
      }
      await refreshBootstrap();
      onClose();
    } catch (err) {
      notify(`保存路由失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  async function unbind() {
    setBusy(true);
    try {
      await dashboardApi.postRelayUnbind(nodeName);
      notify(`${nodeName} 已解绑中转`);
      await refreshBootstrap();
      onClose();
    } catch (err) {
      notify(`解绑失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={(e) => void bind(e)}>
      <div class="field">
        <label for="relay-target-select">选择落地出口节点</label>
        <select
          id="relay-target-select"
          value={target}
          onChange={(e) => setTarget((e.target as HTMLSelectElement).value)}
        >
          {candidates.map((c) => (
            <option key={c.name} value={c.name}>
              {c.name} ({c.host || c.ip || ""})
            </option>
          ))}
        </select>
      </div>
      <div class="dialog-actions">
        {cur?.landing?.host && (
          <button class="btn tiny danger" type="button" disabled={busy} onClick={() => void unbind()}>
            解除绑定
          </button>
        )}
        <button class="btn tiny" type="button" onClick={onClose}>
          取消
        </button>
        <button class="btn tiny primary" type="submit" disabled={busy || !target}>
          保存路由
        </button>
      </div>
    </form>
  );
}

function IspBody({ nodeName, onClose }: { nodeName: string; onClose: () => void }) {
  const [raw, setRaw] = useState("");
  const [busy, setBusy] = useState(false);
  const parsed = parseWebshareProxy(raw);

  async function save(e: Event) {
    e.preventDefault();
    if (!parsed) {
      notify("请粘贴有效的 SOCKS5 / HTTP 住宅代理地址");
      return;
    }
    setBusy(true);
    try {
      await dashboardApi.postEditNode({ name: nodeName, isp: parsed });
      notify(`已为 ${nodeName} 挂载家宽出口`);
      await refreshBootstrap();
      onClose();
    } catch (err) {
      notify(`保存失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  async function clearIsp() {
    setBusy(true);
    try {
      await dashboardApi.postEditNode({ name: nodeName, isp: null });
      notify(`已移除 ${nodeName} 家宽挂载`);
      await refreshBootstrap();
      onClose();
    } catch (err) {
      notify(`移除失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={(e) => void save(e)}>
      <div class="field">
        <label for="isp-raw-input">粘贴代理字符串（支持 host:port:user:pass / socks5:// / curl）</label>
        <textarea
          id="isp-raw-input"
          rows={3}
          value={raw}
          placeholder="socks5://user:pass@198.51.100.10:1080"
          onInput={(e) => setRaw((e.target as HTMLTextAreaElement).value)}
        />
      </div>
      {parsed && (
        <div class="card-subtle small mono">
          协议: {parsed.type} · 地址: {parsed.server}:{parsed.server_port}
          {parsed.username ? ` · 用户: ${parsed.username}` : ""}
        </div>
      )}
      <div class="dialog-actions">
        <button class="btn tiny danger" type="button" disabled={busy} onClick={() => void clearIsp()}>
          清除家宽
        </button>
        <button class="btn tiny" type="button" onClick={onClose}>
          取消
        </button>
        <button class="btn tiny primary" type="submit" disabled={busy || !parsed}>
          挂载保存
        </button>
      </div>
    </form>
  );
}

function SettingsBody({ onClose }: { onClose: () => void }) {
  const [updInfo, setUpdInfo] = useState<{ latest?: string; changelog?: string; has?: boolean }>({});
  const [updStatus, setUpdStatus] = useState("点击右侧检查是否有新版本");
  const [domain, setDomain] = useState(settings.value.domain || "");
  const [domainMsg, setDomainMsg] = useState("");
  const [busy, setBusy] = useState("");

  async function checkUpd() {
    setBusy("check");
    try {
      const res = await dashboardApi.checkUpdate();
      hasUpdate.value = Boolean(res.has_update);
      setUpdInfo({ latest: res.latest_version, changelog: res.changelog, has: Boolean(res.has_update) });
      setUpdStatus(res.has_update ? `发现新版本 ${res.latest_version}` : "当前已是最新版本");
    } catch (err) {
      setUpdStatus(`检查失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy("");
    }
  }

  async function upgrade() {
    setBusy("upgrade");
    setUpdStatus("正在下载校验并平滑重启...");
    try {
      await dashboardApi.performUpgrade(updInfo.latest || "latest");
      setUpdStatus("升级已触发，请稍候片刻刷新页面。");
    } catch (err) {
      setUpdStatus(`升级失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy("");
    }
  }

  async function saveDomain(e: Event) {
    e.preventDefault();
    setBusy("domain");
    try {
      await dashboardApi.postDomainChange(domain.trim());
      setDomainMsg("域名已更新并重载 Caddy");
      await refreshBootstrap();
    } catch (err) {
      setDomainMsg(`更新失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy("");
    }
  }

  return (
    <>
      <div class="card-subtle">
        <div class="banner-row">
          <div>
            <strong>系统版本</strong>{" "}
            <span class="tag mono" id="current-version-tag">
              {settings.value.version || "v1.0.3"}
            </span>
          </div>
          <button class="btn tiny" type="button" id="btn-check-update" disabled={busy === "check"} onClick={() => void checkUpd()}>
            检查更新
          </button>
        </div>
        <div class="small muted" style="margin-top:6px">
          {updStatus}
        </div>
        {updInfo.has && (
          <div style="margin-top:10px">
            {updInfo.changelog && <div class="small muted" style="margin-bottom:8px">{updInfo.changelog}</div>}
            <button class="btn tiny primary" type="button" disabled={busy === "upgrade"} onClick={() => void upgrade()}>
              立即更新到 {updInfo.latest}
            </button>
          </div>
        )}
      </div>

      <form class="card-subtle" onSubmit={(e) => void saveDomain(e)}>
        <div class="field" style="margin-bottom:8px">
          <label for="custom-domain-input">自定义面板域名（可选）</label>
          <input
            id="custom-domain-input"
            type="text"
            autocomplete="off"
            value={domain}
            placeholder="vpn.example.com"
            onInput={(e) => setDomain((e.target as HTMLInputElement).value)}
          />
        </div>
        <div class="banner-row">
          <span class="small muted">{domainMsg}</span>
          <button class="btn tiny primary" type="submit" disabled={busy === "domain"}>
            绑定域名
          </button>
        </div>
      </form>

      <div class="dialog-actions">
        <button class="btn tiny primary" type="button" onClick={onClose}>
          完成
        </button>
      </div>
    </>
  );
}

function AccountBody({ onClose }: { onClose: () => void }) {
  const [currPass, setCurrPass] = useState("");
  const [newUser, setNewUser] = useState("");
  const [newPass, setNewPass] = useState("");
  const [confirmPass, setConfirmPass] = useState("");
  const [statusMsg, setStatusMsg] = useState("");
  const [doneUser, setDoneUser] = useState("");
  const [busy, setBusy] = useState(false);

  const score = newPass ? validatePasswordStrength(newPass).score : 0;

  async function submit(e: Event) {
    e.preventDefault();
    if (!currPass) {
      setStatusMsg("请输入当前密码");
      return;
    }
    if (newUser.trim() && !isValidUsername(newUser.trim())) {
      setStatusMsg("用户名仅支持字母、数字及 _ . -");
      return;
    }
    if (newPass && newPass.length < 12) {
      setStatusMsg("新密码至少 12 位");
      return;
    }
    if (newPass && newPass !== confirmPass) {
      setStatusMsg("两次输入的新密码不一致");
      return;
    }
    setBusy(true);
    setStatusMsg("");
    try {
      await dashboardApi.postPasswordChange({
        current: currPass,
        username: newUser.trim(),
        new: newPass,
        confirm: confirmPass,
      });
      setDoneUser(newUser.trim() || user.value);
    } catch (err) {
      setStatusMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  if (doneUser) {
    return (
      <div class="card-subtle" style="text-align:center">
        <strong style="font-size:15px">凭据已更新</strong>
        <p class="small muted">新账号：{doneUser}，请刷新页面使用新凭据重新登录。</p>
        <button class="btn primary" type="button" onClick={() => window.location.reload()}>
          立即重新登录
        </button>
      </div>
    );
  }

  return (
    <form id="settings-cred-form" autocomplete="off" onSubmit={(e) => void submit(e)}>
      <div class="field">
        <label for="settings-curr-pass">当前密码</label>
        <input
          id="settings-curr-pass"
          type="password"
          autocomplete="current-password"
          required
          value={currPass}
          onInput={(e) => setCurrPass((e.target as HTMLInputElement).value)}
        />
      </div>
      <div class="field">
        <label for="settings-username">新用户名（选填，留空不变）</label>
        <input
          id="settings-username"
          type="text"
          autocomplete="off"
          value={newUser}
          placeholder={user.value}
          onInput={(e) => setNewUser((e.target as HTMLInputElement).value)}
        />
      </div>
      <div class="field">
        <label for="settings-new-pass">
          <span>新密码</span>
          <span class="small muted">至少 12 位</span>
        </label>
        <input
          id="settings-new-pass"
          type="password"
          autocomplete="new-password"
          minLength={12}
          value={newPass}
          onInput={(e) => setNewPass((e.target as HTMLInputElement).value)}
        />
        {newPass && (
          <div class="strength-bar" aria-hidden="true">
            {[1, 2, 3, 4].map((i) => (
              <div key={i} class={`strength-seg ${score >= i ? `s${score}` : ""}`} />
            ))}
          </div>
        )}
      </div>
      <div class="field">
        <label for="settings-confirm-pass">确认新密码</label>
        <input
          id="settings-confirm-pass"
          type="password"
          autocomplete="new-password"
          value={confirmPass}
          onInput={(e) => setConfirmPass((e.target as HTMLInputElement).value)}
        />
      </div>
      {statusMsg && (
        <div class="small text-bad" role="status" style="margin-bottom:8px">
          {statusMsg}
        </div>
      )}
      <div class="dialog-actions">
        <button class="btn tiny" type="button" onClick={onClose}>
          取消
        </button>
        <button class="btn tiny primary" type="submit" disabled={busy}>
          {busy ? "保存中..." : "保存修改"}
        </button>
      </div>
    </form>
  );
}

function BackupBody({
  mode,
  fileText,
  onClose,
}: {
  mode: "export" | "import";
  fileText?: string;
  onClose: () => void;
}) {
  const [pass, setPass] = useState("");
  const [confirm, setConfirm] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: Event) {
    e.preventDefault();
    if (pass.length < 10) {
      setErrMsg("备份口令至少 10 位");
      return;
    }
    if (mode === "export" && pass !== confirm) {
      setErrMsg("两次输入的口令不一致");
      return;
    }
    setBusy(true);
    setErrMsg("");
    try {
      if (mode === "export") {
        const raw = await dashboardApi.getBackup();
        const env = await encryptBackupPayload(raw, pass);
        const blob = new Blob([JSON.stringify(env, null, 2)], { type: "application/json" });
        const a = document.createElement("a");
        a.href = URL.createObjectURL(blob);
        a.download = `ownline-backup-${new Date().toISOString().slice(0, 10)}.json`;
        a.click();
        URL.revokeObjectURL(a.href);
        notify("加密备份文件已导出");
        onClose();
      } else {
        const parsed = JSON.parse(fileText || "{}");
        const payload = (
          isEncryptedBackupEnvelope(parsed) ? await decryptBackupPayload(parsed, pass) : parsed
        ) as Record<string, unknown>;
        await dashboardApi.postRestore(payload);
        notify("备份已恢复");
        await refreshBootstrap();
        onClose();
      }
    } catch (err) {
      setErrMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={(e) => void submit(e)} autocomplete="off">
      <p class="small muted" style="margin-top:0">
        {mode === "export" ? "仅本机 AES-256-GCM 加密，遗失口令无法找回。" : "请输入导出该备份时设置的加密口令。"}
      </p>
      <div class="field">
        <label for="backup-password">备份口令</label>
        <input
          id="backup-password"
          type="password"
          autocomplete="new-password"
          minLength={10}
          required
          value={pass}
          onInput={(e) => setPass((e.target as HTMLInputElement).value)}
        />
      </div>
      {mode === "export" && (
        <div class="field">
          <label for="backup-confirm">确认备份口令</label>
          <input
            id="backup-confirm"
            type="password"
            autocomplete="new-password"
            required
            value={confirm}
            onInput={(e) => setConfirm((e.target as HTMLInputElement).value)}
          />
        </div>
      )}
      {errMsg && (
        <div class="small text-bad" role="status" style="margin-bottom:8px">
          {errMsg}
        </div>
      )}
      <div class="dialog-actions">
        <button class="btn tiny" type="button" onClick={onClose}>
          取消
        </button>
        <button class="btn tiny primary" type="submit" disabled={busy}>
          {busy ? "处理中..." : mode === "export" ? "加密导出" : "解密恢复"}
        </button>
      </div>
    </form>
  );
}

function FeedbackBody({ onClose }: { onClose: () => void }) {
  const [msg, setMsg] = useState("");
  const [contact, setContact] = useState("");
  const [sent, setSent] = useState(false);
  const [busy, setBusy] = useState(false);

  const diagSummary = sanitizeAiPromptText(
    redactLog(
      `version=${settings.value.version || "unknown"} nodes=${nodes.value.length}\n${logsText.value.slice(-800)}`,
    ),
    [],
    { ensureGuard: true },
  );

  async function submit(e: Event) {
    e.preventDefault();
    setBusy(true);
    try {
      await dashboardApi.postFeedback({
        message: sanitizeAiPromptText(redactLog(msg.trim())),
        contact: contact.trim(),
        diagnostics: diagSummary,
      });
      setSent(true);
      notify("脱敏诊断反馈已发送");
    } catch (err) {
      notify(`发送失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  if (sent) {
    return (
      <div class="card-subtle" style="text-align:center">
        <strong>感谢反馈</strong>
        <p class="small muted">脱敏后的现场诊断已记录。</p>
        <button class="btn tiny primary" type="button" onClick={onClose}>
          完成
        </button>
      </div>
    );
  }

  return (
    <form onSubmit={(e) => void submit(e)}>
      <div class="field">
        <label for="feedback-message">
          <span>问题描述（选填）</span>
          <span class="small muted num">{msg.length}/2000</span>
        </label>
        <textarea
          id="feedback-message"
          rows={3}
          maxLength={2000}
          value={msg}
          placeholder="描述遇到的问题或建议"
          onInput={(e) => setMsg((e.target as HTMLTextAreaElement).value)}
        />
      </div>
      <div class="field">
        <label for="feedback-contact">联系方式（选填）</label>
        <input
          id="feedback-contact"
          type="text"
          maxLength={128}
          value={contact}
          placeholder="邮箱 / Telegram / 微信"
          onInput={(e) => setContact((e.target as HTMLInputElement).value)}
        />
      </div>
      <details style="margin-bottom:10px">
        <summary class="small muted" style="cursor:pointer">
          查看自动附带的脱敏诊断指纹
        </summary>
        <pre class="log-pre" style="margin-top:8px;max-height:120px">
          {diagSummary}
        </pre>
      </details>
      <div class="dialog-actions">
        <button
          class="btn tiny"
          type="button"
          onClick={() => void copyText(`${msg}\n\n${diagSummary}`).then((ok) => notify(ok ? "脱敏报告已复制" : "请手动复制"))}
        >
          <Icon name="copy" size={13} />
          <span>复制报告</span>
        </button>
        <button class="btn tiny primary" type="submit" disabled={busy}>
          {busy ? "发送中..." : "发送反馈"}
        </button>
      </div>
    </form>
  );
}

export function Modals() {
  const m = activeModal.value;
  const close = () => {
    activeModal.value = null;
  };
  const [confirmBusy, setConfirmBusy] = useState(false);

  return (
    <>
      <Sheet id="client-hub-dialog" title="连接本机客户端" icon="zap" open={m?.kind === "client-hub"} onClose={close}>
        <ClientHubBody onClose={close} />
      </Sheet>

      <Sheet id="qr-dialog" title="扫码导入订阅" icon="qr" open={m?.kind === "qr"} onClose={close}>
        {subUrl.value && (
          <img
            class="qr-img"
            src={`/api/qr?data=${encodeURIComponent(subUrl.value)}`}
            alt="订阅二维码"
          />
        )}
        <div class="copy-box">{subUrl.value}</div>
        <div class="dialog-actions">
          <button
            class="btn tiny"
            type="button"
            onClick={() => void copyText(subUrl.value).then((ok) => notify(ok ? "链接已复制" : "请手动复制"))}
          >
            复制链接
          </button>
          <button class="btn tiny primary" type="button" onClick={close}>
            完成
          </button>
        </div>
      </Sheet>

      <Sheet
        id="relay-dialog"
        title={m?.kind === "relay" ? `中转路由 · ${m.nodeName}` : "中转路由"}
        icon="globe"
        open={m?.kind === "relay"}
        onClose={close}
      >
        {m?.kind === "relay" && <RelayBody nodeName={m.nodeName} onClose={close} />}
      </Sheet>

      <Sheet
        id="isp-dialog"
        title={m?.kind === "isp" ? `挂载家宽 · ${m.nodeName}` : "挂载家宽"}
        icon="home"
        open={m?.kind === "isp"}
        onClose={close}
      >
        {m?.kind === "isp" && <IspBody nodeName={m.nodeName} onClose={close} />}
      </Sheet>

      <Sheet id="settings-dialog" title="偏好设置与更新" icon="settings" open={m?.kind === "settings"} onClose={close}>
        <SettingsBody onClose={close} />
      </Sheet>

      <Sheet id="account-dialog" title="账户与安全" icon="lock" open={m?.kind === "account"} onClose={close}>
        <AccountBody onClose={close} />
      </Sheet>

      <Sheet
        id="backup-dialog"
        title={m?.kind === "backup" && m.mode === "import" ? "解密恢复备份" : "备份加密口令"}
        icon="hard-drive"
        open={m?.kind === "backup"}
        onClose={close}
      >
        {m?.kind === "backup" && <BackupBody mode={m.mode} fileText={m.fileText} onClose={close} />}
      </Sheet>

      <Sheet id="feedback-dialog" title="反馈与诊断" icon="message-square" open={m?.kind === "feedback"} onClose={close}>
        <FeedbackBody onClose={close} />
      </Sheet>

      <Sheet
        id="confirm-dialog"
        title={m?.kind === "confirm" ? m.title : "确认操作"}
        icon="alert"
        open={m?.kind === "confirm"}
        onClose={close}
      >
        {m?.kind === "confirm" && (
          <>
            <p class="small muted" style="margin:0">
              {m.message}
            </p>
            <div class="dialog-actions">
              <button class="btn tiny" type="button" disabled={confirmBusy} onClick={close}>
                取消
              </button>
              <button
                class={`btn tiny ${m.danger ? "danger" : "primary"}`}
                type="button"
                disabled={confirmBusy}
                onClick={() => {
                  setConfirmBusy(true);
                  Promise.resolve(m.onConfirm())
                    .catch((err) => notify(`操作失败：${err instanceof Error ? err.message : String(err)}`))
                    .finally(() => {
                      setConfirmBusy(false);
                      close();
                    });
                }}
              >
                {confirmBusy ? "执行中..." : m.confirmLabel}
              </button>
            </div>
          </>
        )}
      </Sheet>
    </>
  );
}
