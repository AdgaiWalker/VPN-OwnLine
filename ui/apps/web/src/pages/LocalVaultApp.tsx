import type { JSX } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import {
  hasSSHPrivateKeyHeader,
  isSSHPrivateKeyEncrypted,
  parseSSHAddressSpec,
} from "@ownline/core-sdk/src/domain/ssh";
import { createImeGuard } from "@ownline/core-sdk/src/domain/ux";
import { parseJsonResponse } from "@ownline/core-sdk/src/transport";
import onboarding from "@ownline/core-sdk/src/generated/onboarding.json";
import { Icon } from "@ownline/ui-kit/src/components/Icon";

type VaultSlot = "ssh" | "tencent_api" | "webshare_isp" | "panel_auth";

const TITLES: Record<VaultSlot, string> = {
  ssh: "输入服务器 SSH 凭据",
  tencent_api: "输入腾讯云只读 API 密钥",
  webshare_isp: "输入静态住宅代理凭据",
  panel_auth: "输入管理面板登录凭据",
};

interface VaultSummary {
  username?: string;
  host?: string;
  ssh_port?: number;
  secret_id_masked?: string;
  protocol?: string;
  port?: number;
  dashboard_url?: string;
}

function formatSummary(slot: string, s?: VaultSummary | null): string {
  if (!s) return "";
  if (slot === "ssh") return `${s.username || "root"}@${s.host || ""}:${s.ssh_port || 22}`;
  if (slot === "tencent_api") return `SecretId ${s.secret_id_masked || "****"}`;
  if (slot === "webshare_isp") return `${s.protocol || "socks"}://${s.host || ""}:${s.port || ""}`;
  if (slot === "panel_auth") {
    return `${s.username || "admin"}${s.dashboard_url ? ` · ${s.dashboard_url}` : ""}`;
  }
  return "";
}

async function vaultApi<T>(path: string, body?: unknown): Promise<T> {
  const resp = await fetch(
    path,
    body
      ? { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }
      : { cache: "no-store" },
  );
  const data = await parseJsonResponse<Record<string, unknown>>(resp).catch(() => ({} as Record<string, unknown>));
  if (!resp.ok) {
    const err = new Error(String(data.message || data.error || `操作未完成（HTTP ${resp.status}）。`)) as Error & {
      data?: Record<string, unknown>;
      status?: number;
    };
    err.data = data;
    err.status = resp.status;
    throw err;
  }
  return data as T;
}

export function LocalVaultApp() {
  const [reqId, setReqId] = useState("");
  const [activeSlot, setActiveSlot] = useState<VaultSlot | "">("");
  const [contextText, setContextText] = useState("");
  const [cardVisible, setCardVisible] = useState(false);
  const [doneState, setDoneState] = useState<{ handle: string; summary: string } | null>(null);
  const [status, setStatus] = useState<{ text: string; kind: "" | "error" }>({ text: "", kind: "" });
  const [busy, setBusy] = useState(false);

  const [sshHost, setSshHost] = useState("");
  const [sshCred, setSshCred] = useState("");
  const [sshKey, setSshKey] = useState("");
  const [sshPassphrase, setSshPassphrase] = useState("");
  const [needPassphrase, setNeedPassphrase] = useState(false);
  const [tcId, setTcId] = useState("");
  const [tcKey, setTcKey] = useState("");
  const [ispProxy, setIspProxy] = useState("");
  const [panelUrl, setPanelUrl] = useState("");
  const [panelUser, setPanelUser] = useState("admin");
  const [panelPw, setPanelPw] = useState("");
  const [showSec, setShowSec] = useState({ ssh: false, isp: false, panel: false });
  const [invalidId, setInvalidId] = useState("");

  const doneTitleRef = useRef<HTMLHeadingElement>(null);
  const imeRef = useRef(createImeGuard());

  const clearAllSecrets = () => {
    setSshCred("");
    setSshKey("");
    setSshPassphrase("");
    setNeedPassphrase(false);
    setTcId("");
    setTcKey("");
    setIspProxy("");
    setPanelPw("");
    setShowSec({ ssh: false, isp: false, panel: false });
  };

  useEffect(() => {
    const ime = imeRef.current;
    const onCompEnd = (e: Event) => ime.markCompositionEnd(e.target);
    const onKeyDown = (e: KeyboardEvent) => {
      if (ime.shouldBlockKeydown(e)) {
        e.preventDefault();
        e.stopPropagation();
      }
    };
    document.addEventListener("compositionend", onCompEnd, true);
    document.addEventListener("keydown", onKeyDown, true);

    const id = new URLSearchParams(typeof location !== "undefined" ? location.search : "").get("req") || "";
    setReqId(id);
    if (!id) {
      setStatus({ text: "缺少凭据请求编号，请回到刚才的界面重新发起授权页。", kind: "error" });
    } else {
      vaultApi<{
        state: string;
        slot: VaultSlot;
        handle?: string;
        summary?: VaultSummary;
        label?: string;
        target_hint?: string;
      }>(`/api/vault/status?id=${encodeURIComponent(id)}`)
        .then((info) => {
          if (info.state === "submitted") {
            clearAllSecrets();
            setCardVisible(false);
            setDoneState({ handle: info.handle || "", summary: formatSummary(info.slot, info.summary) });
            return;
          }
          if (info.state !== "pending") {
            setStatus({
              text:
                info.state === "expired"
                  ? "凭据输入请求已超时，请回到刚才的界面重新发起。"
                  : "该凭据输入请求已取消。",
              kind: "error",
            });
            return;
          }
          setActiveSlot(info.slot);
          const ctx = [info.label, info.target_hint].filter(Boolean).join(" · ");
          setContextText(ctx);
          if (info.slot === "ssh" && info.target_hint) setSshHost(info.target_hint);
          setCardVisible(true);
        })
        .catch((err) => {
          setStatus({ text: err?.message || "无法读取凭据请求状态。", kind: "error" });
        });
    }

    return () => {
      document.removeEventListener("compositionend", onCompEnd, true);
      document.removeEventListener("keydown", onKeyDown, true);
    };
  }, []);

  const fail = (id: string, msg: string) => {
    setInvalidId(id);
    setStatus({ text: msg, kind: "error" });
    document.getElementById(id)?.focus();
  };

  async function onSubmit(e: JSX.TargetedSubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    if (busy || !reqId || !activeSlot) return;
    setInvalidId("");

    let payload: Record<string, unknown> = {};
    if (activeSlot === "ssh") {
      if (!sshKey && hasSSHPrivateKeyHeader(sshCred)) {
        return fail("vault-ssh-credential", "请在凭据栏粘贴完整的 SSH 私钥。");
      }
      const spec = parseSSHAddressSpec(sshHost.trim());
      if (!sshHost.trim() || !spec.validPort || !spec.host) {
        return fail(
          "vault-ssh-host",
          !spec.validPort ? "SSH 端口须为 1–65535 的整数。" : "请输入有效的服务器地址。",
        );
      }
      if (!sshKey && !sshCred.trim()) {
        return fail("vault-ssh-credential", "请输入服务器密码或粘贴 SSH 私钥。");
      }
      setSshHost(spec.normalized || spec.host);
      payload = {
        host: spec.host,
        username: spec.username,
        ssh_port: spec.port,
        ...(sshKey
          ? { private_key: sshKey, ...(sshPassphrase ? { passphrase: sshPassphrase } : {}) }
          : { password: sshCred }),
      };
    } else if (activeSlot === "tencent_api") {
      if (!tcId.trim()) return fail("vault-tencent-id", "请输入腾讯云只读子账号 SecretId。");
      if (!tcKey.trim()) return fail("vault-tencent-key", "请输入腾讯云只读子账号 SecretKey。");
      payload = { secret_id: tcId.trim(), secret_key: tcKey.trim() };
    } else if (activeSlot === "webshare_isp") {
      if (!ispProxy.trim()) return fail("vault-isp-proxy", "请粘贴静态住宅代理串。");
      payload = { proxy_url: ispProxy.trim() };
    } else if (activeSlot === "panel_auth") {
      if (!panelPw) return fail("vault-panel-password", "请输入管理面板密码。");
      payload = {
        dashboard_url: panelUrl.trim(),
        username: panelUser.trim() || "admin",
        password: panelPw,
      };
    }

    setBusy(true);
    setStatus({ text: "正在存入本机内存…", kind: "" });
    try {
      const data = await vaultApi<{ handle?: string; summary?: VaultSummary }>("/api/vault/submit", {
        request_id: reqId,
        payload,
      });
      clearAllSecrets();
      setCardVisible(false);
      setDoneState({ handle: data.handle || "", summary: formatSummary(activeSlot, data.summary) });
      setStatus({ text: "", kind: "" });
      setTimeout(() => doneTitleRef.current?.focus(), 0);
    } catch (err) {
      const e2 = err as Error & { data?: { code?: string } };
      if (e2.data?.code === "INVALID_KEY" && sshKey) {
        setNeedPassphrase(true);
      }
      setStatus({ text: e2.message || "提交未成功，请核对输入。", kind: "error" });
    } finally {
      payload = {};
      setBusy(false);
    }
  }

  async function onCancel() {
    if (busy || !reqId) return;
    setBusy(true);
    clearAllSecrets();
    try {
      await vaultApi("/api/vault/cancel", { request_id: reqId });
      setCardVisible(false);
      setStatus({ text: "已取消输入，可关闭此页面。", kind: "" });
    } catch (err) {
      setStatus({ text: (err as Error)?.message || "取消失败。", kind: "error" });
    } finally {
      setBusy(false);
    }
  }

  const isp = onboarding.webshare_isp;

  return (
    <main>
      <header>
        <div class="brand-lockup">
          <span class="brand-mark" aria-hidden="true">
            <svg width="15" height="15" viewBox="0 0 32 32" fill="none">
              <path
                d="M9.5 12C7.3 12 5.8 13.7 5.8 16C5.8 18.3 7.3 20 9.5 20C12.8 20 15.6 16 16 16C16.4 16 19.2 20 22.5 20C24.7 20 26.2 18.3 26.2 16C26.2 13.7 24.7 12 22.5 12C19.2 12 16.4 16 16 16C15.6 16 12.8 12 9.5 12Z"
                stroke="#ffffff"
                stroke-width="2.6"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </span>
          <strong>
            OwnLine <small>Evergreen</small>
          </strong>
        </div>
        <span>本机安全输入</span>
      </header>

      <div class="stage-card">
        <section id="vault-card" hidden={!cardVisible} aria-labelledby="vault-title">
          <h1 id="vault-title" tabIndex={-1}>
            <Icon name="lock" />
            {activeSlot ? TITLES[activeSlot] : "输入本机凭据"}
          </h1>
          <p id="vault-context" class="vault-context" hidden={!contextText}>
            {contextText}
          </p>
          <div class="vault-badge">
            <Icon name="shield" />
            <span>仅驻本机内存 · 不落盘</span>
          </div>

          <form id="vault-form" method="post" noValidate onSubmit={onSubmit}>
            <fieldset id="slot-ssh" hidden={activeSlot !== "ssh"} disabled={activeSlot !== "ssh"} aria-label="SSH 服务器凭据">
              <label>
                服务器地址
                <input
                  id="vault-ssh-host"
                  name="host"
                  required
                  placeholder="公网 IPv4 或域名"
                  autocomplete="off"
                  autocapitalize="off"
                  spellcheck={false}
                  value={sshHost}
                  aria-invalid={invalidId === "vault-ssh-host" ? "true" : undefined}
                  onInput={(e) => {
                    setSshHost(e.currentTarget.value);
                    if (invalidId === "vault-ssh-host") setInvalidId("");
                  }}
                />
              </label>

              <label for="vault-ssh-credential" class="secret-label">
                服务器密码或 SSH 私钥
              </label>
              <div class="secret-field">
                <input
                  id="vault-ssh-credential"
                  name="password"
                  type={showSec.ssh ? "text" : "password"}
                  required={!sshKey}
                  placeholder="输入密码或粘贴完整私钥"
                  autocomplete="off"
                  spellcheck={false}
                  aria-describedby="vault-ssh-key-status"
                  aria-invalid={invalidId === "vault-ssh-credential" ? "true" : undefined}
                  value={sshCred}
                  onInput={(e) => {
                    setSshCred(e.currentTarget.value);
                    setSshKey("");
                    setNeedPassphrase(false);
                    if (invalidId === "vault-ssh-credential") setInvalidId("");
                  }}
                  onPaste={(e) => {
                    const txt = e.clipboardData?.getData("text/plain") || "";
                    if (hasSSHPrivateKeyHeader(txt)) {
                      e.preventDefault();
                      setSshCred("");
                      setSshKey(txt);
                      setNeedPassphrase(isSSHPrivateKeyEncrypted(txt));
                    }
                  }}
                />
                <button
                  type="button"
                  class="pw-toggle"
                  data-toggle-secret="vault-ssh-credential"
                  aria-label={showSec.ssh ? "隐藏密码" : "显示密码"}
                  aria-pressed={showSec.ssh ? "true" : "false"}
                  onClick={() => setShowSec((s) => ({ ...s, ssh: !s.ssh }))}
                >
                  <Icon name={showSec.ssh ? "eye-off" : "eye"} />
                </button>
              </div>
              <span id="vault-ssh-key-status" role="status">
                {sshKey ? "已粘贴 SSH 私钥" : ""}
              </span>
              <div id="vault-ssh-passphrase-wrap" hidden={!needPassphrase}>
                <label for="vault-ssh-passphrase">
                  私钥密码
                  <input
                    id="vault-ssh-passphrase"
                    name="passphrase"
                    type="password"
                    autocomplete="off"
                    value={sshPassphrase}
                    onInput={(e) => setSshPassphrase(e.currentTarget.value)}
                  />
                </label>
              </div>
            </fieldset>

            <fieldset
              id="slot-tencent_api"
              hidden={activeSlot !== "tencent_api"}
              disabled={activeSlot !== "tencent_api"}
              aria-label="腾讯云只读 API 密钥"
            >
              <div class="row">
                <label>
                  SecretId
                  <input
                    id="vault-tencent-id"
                    name="secret_id"
                    type="password"
                    required
                    maxLength={256}
                    autocomplete="off"
                    spellcheck={false}
                    value={tcId}
                    aria-invalid={invalidId === "vault-tencent-id" ? "true" : undefined}
                    onInput={(e) => setTcId(e.currentTarget.value)}
                  />
                </label>
                <label>
                  SecretKey
                  <input
                    id="vault-tencent-key"
                    name="secret_key"
                    type="password"
                    required
                    maxLength={256}
                    autocomplete="off"
                    spellcheck={false}
                    value={tcKey}
                    aria-invalid={invalidId === "vault-tencent-key" ? "true" : undefined}
                    onInput={(e) => setTcKey(e.currentTarget.value)}
                  />
                </label>
              </div>
            </fieldset>

            <fieldset
              id="slot-webshare_isp"
              hidden={activeSlot !== "webshare_isp"}
              disabled={activeSlot !== "webshare_isp"}
              aria-label="Webshare 静态住宅代理"
            >
              <label for="vault-isp-proxy" class="secret-label">
                静态住宅代理串
              </label>
              <div class="secret-field">
                <input
                  id="vault-isp-proxy"
                  name="proxy_url"
                  type={showSec.isp ? "text" : "password"}
                  required
                  placeholder="粘贴 ip:port:user:pass 或代理串"
                  autocomplete="off"
                  spellcheck={false}
                  value={ispProxy}
                  aria-invalid={invalidId === "vault-isp-proxy" ? "true" : undefined}
                  onInput={(e) => setIspProxy(e.currentTarget.value)}
                />
                <button
                  type="button"
                  class="pw-toggle"
                  data-toggle-secret="vault-isp-proxy"
                  aria-label={showSec.isp ? "隐藏密码" : "显示密码"}
                  aria-pressed={showSec.isp ? "true" : "false"}
                  onClick={() => setShowSec((s) => ({ ...s, isp: !s.isp }))}
                >
                  <Icon name={showSec.isp ? "eye-off" : "eye"} />
                </button>
              </div>
              <details id="vault-webshare-guide" class="guide-disclosure">
                <summary>如何获取 Webshare 静态住宅代理？</summary>
                <div class="guide-body">
                  <p>
                    <a href={isp.url} target="_blank" rel="noopener noreferrer">
                      打开 Webshare 官网
                    </a>
                    （{isp.cost_range}）可用{" "}
                    <a href={isp.purity_check_url} target="_blank" rel="noopener noreferrer">
                      ippure.com
                    </a>{" "}
                    验纯净度：{isp.select_hint}
                  </p>
                  <p>
                    <strong>可直接粘贴的格式：</strong>
                    {isp.paste_formats.map((f, idx) => (
                      <span key={f}>
                        {idx > 0 ? " / " : ""}
                        <code>{f}</code>
                      </span>
                    ))}
                  </p>
                  <p class="field-note">
                    核实日期：{onboarding.checked_at} · {onboarding.price_note}
                  </p>
                </div>
              </details>
            </fieldset>

            <fieldset
              id="slot-panel_auth"
              hidden={activeSlot !== "panel_auth"}
              disabled={activeSlot !== "panel_auth"}
              aria-label="管理后台密码"
            >
              <label>
                管理面板地址（可选）
                <input
                  id="vault-panel-url"
                  name="dashboard_url"
                  type="url"
                  placeholder="https://..."
                  autocomplete="off"
                  autocapitalize="off"
                  spellcheck={false}
                  value={panelUrl}
                  onInput={(e) => setPanelUrl(e.currentTarget.value)}
                />
              </label>
              <div class="row">
                <label>
                  管理员账号
                  <input
                    id="vault-panel-user"
                    name="username"
                    required
                    autocomplete="off"
                    autocapitalize="off"
                    spellcheck={false}
                    value={panelUser}
                    onInput={(e) => setPanelUser(e.currentTarget.value)}
                  />
                </label>
                <label>
                  面板密码
                  <div class="secret-field">
                    <input
                      id="vault-panel-password"
                      name="password"
                      type={showSec.panel ? "text" : "password"}
                      required
                      autocomplete="off"
                      value={panelPw}
                      aria-invalid={invalidId === "vault-panel-password" ? "true" : undefined}
                      onInput={(e) => setPanelPw(e.currentTarget.value)}
                    />
                    <button
                      type="button"
                      class="pw-toggle"
                      data-toggle-secret="vault-panel-password"
                      aria-label={showSec.panel ? "隐藏密码" : "显示密码"}
                      aria-pressed={showSec.panel ? "true" : "false"}
                      onClick={() => setShowSec((s) => ({ ...s, panel: !s.panel }))}
                    >
                      <Icon name={showSec.panel ? "eye-off" : "eye"} />
                    </button>
                  </div>
                </label>
              </div>
            </fieldset>

            <div class="actions">
              <button id="vault-submit" type="submit" disabled={busy}>
                <Icon name="shield" />
                <span>安全存入本机内存</span>
              </button>
              <button id="vault-cancel" class="secondary" type="button" disabled={busy} onClick={onCancel}>
                取消
              </button>
            </div>
          </form>
        </section>

        <section id="vault-done" hidden={!doneState} aria-labelledby="vault-done-title">
          <h1 id="vault-done-title" ref={doneTitleRef} tabIndex={-1}>
            <Icon name="check" />
            已存入本机内存
          </h1>
          <div class="target-card">
            <div>
              <strong id="vault-handle-out">{doneState?.handle || ""}</strong>
              <span id="vault-summary-out">{doneState?.summary || ""}</span>
            </div>
          </div>
        </section>

        <p id="vault-status" data-kind={status.kind} role="status" aria-live="polite">
          {status.text}
        </p>
      </div>
    </main>
  );
}
