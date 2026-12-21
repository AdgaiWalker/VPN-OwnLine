import type { JSX } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import {
  copyText,
  hasSSHPrivateKeyHeader,
  isSSHPrivateKeyEncrypted,
  parseSSHAddressSpec,
  parseServerBundle,
  parseWebshareProxy,
  requestJson,
} from "@ownline/core-sdk";
import { webshare_isp } from "@ownline/core-sdk/src/generated/onboarding.json";
import { BrandMark, Icon, SecretInput, useAsyncAction, useImeGuardEffect } from "@ownline/ui-kit";

type VaultSlot = "ssh" | "tencent_api" | "webshare_isp" | "panel_auth";
interface VaultSummary {
  username?: string;
  host?: string;
  ssh_port?: number;
  secret_id_prefix?: string;
  proxy_host?: string;
  proxy_port?: number;
  dashboard_url?: string;
}

const TITLES: Record<VaultSlot, string> = {
  ssh: "输入服务器 SSH 登录信息",
  tencent_api: "输入腾讯云只读 API 密钥",
  webshare_isp: "输入静态住宅代理（ISP）",
  panel_auth: "输入管理面板登录凭据",
};

function formatSummary(slot: string, s?: VaultSummary | null): string {
  if (!s) return "凭据已存入本机内存。";
  if (slot === "ssh") return `目标：${s.username || "root"}@${s.host || ""}:${s.ssh_port || 22}`;
  if (slot === "tencent_api") return `SecretId 前缀：${s.secret_id_prefix || "***"}`;
  if (slot === "webshare_isp") return `代理出口：${s.proxy_host || ""}:${s.proxy_port || ""}`;
  return `面板账号：${s.username || "admin"}${s.dashboard_url ? ` · ${s.dashboard_url}` : ""}`;
}

const EMPTY_FORM = {
  sshHost: "",
  sshCred: "",
  sshKey: "",
  sshPassphrase: "",
  needPassphrase: false,
  tcId: "",
  tcKey: "",
  ispProxy: "",
  panelUrl: "",
  panelUser: "admin",
  panelPw: "",
};

export function LocalVaultApp() {
  useImeGuardEffect();
  const [req, setReq] = useState<{ id: string; slot: VaultSlot | ""; ctx: string; visible: boolean }>({
    id: "",
    slot: "",
    ctx: "",
    visible: false,
  });
  const [done, setDone] = useState<{ handle: string; summary: string } | null>(null);
  const [status, setStatus] = useState<{ text: string; kind: "" | "error"; invalid: string }>({
    text: "",
    kind: "",
    invalid: "",
  });
  const [f, setF] = useState(EMPTY_FORM);
  const { busy, run } = useAsyncAction();
  const doneRef = useRef<HTMLHeadingElement>(null);

  const patch = (p: Partial<typeof EMPTY_FORM>) => setF((cur) => ({ ...cur, ...p }));
  const clearSecrets = () => setF((cur) => ({ ...EMPTY_FORM, sshHost: cur.sshHost, panelUrl: cur.panelUrl, panelUser: cur.panelUser }));

  useEffect(() => {
    const id = new URLSearchParams(typeof location !== "undefined" ? location.search : "").get("req") || "";
    if (!id) {
      setStatus({ text: "缺少凭据请求编号，请回到刚才的界面重新发起授权页。", kind: "error", invalid: "" });
      return;
    }
    requestJson<{ state: string; slot: VaultSlot; handle?: string; summary?: VaultSummary; label?: string; target_hint?: string }>(
      `/api/vault/status?id=${encodeURIComponent(id)}`,
      { timeoutMs: 15000 },
    )
      .then((info) => {
        if (info.state === "submitted") {
          clearSecrets();
          setDone({ handle: info.handle || "", summary: formatSummary(info.slot, info.summary) });
          return;
        }
        if (info.state !== "pending") {
          setStatus({
            text: info.state === "expired" ? "凭据输入请求已超时，请回到刚才的界面重新发起。" : "该凭据输入请求已取消。",
            kind: "error",
            invalid: "",
          });
          return;
        }
        setReq({ id, slot: info.slot, ctx: [info.label, info.target_hint].filter(Boolean).join(" · "), visible: true });
        if (info.slot === "ssh" && info.target_hint) patch({ sshHost: info.target_hint });
      })
      .catch((err) => setStatus({ text: err?.message || "无法读取凭据请求状态。", kind: "error", invalid: "" }));
  }, []);

  const fail = (invalid: string, text: string) => {
    setStatus({ text, kind: "error", invalid });
    document.getElementById(invalid)?.focus();
  };

  function handleSshHostInput(val: string) {
    const bundle = parseServerBundle(val);
    if (bundle.isBundle && (val.includes("\n") || bundle.privateKey || bundle.password)) {
      patch({
        sshHost: bundle.normalizedAddress || bundle.host,
        ...(bundle.privateKey ? { sshKey: bundle.privateKey, sshCred: "", needPassphrase: isSSHPrivateKeyEncrypted(bundle.privateKey) } : {}),
        ...(!bundle.privateKey && bundle.password ? { sshCred: bundle.password, sshKey: "", sshPassphrase: "", needPassphrase: false } : {}),
      });
      return;
    }
    patch({ sshHost: val });
  }

  function handleSshCredInput(val: string) {
    if (hasSSHPrivateKeyHeader(val)) {
      patch({ sshKey: val, sshCred: "", needPassphrase: isSSHPrivateKeyEncrypted(val) });
    } else {
      patch({ sshCred: val, sshKey: "", sshPassphrase: "", needPassphrase: false });
    }
  }

  const clearSshKey = () => patch({ sshKey: "", sshPassphrase: "", needPassphrase: false });

  async function onSubmit(e: JSX.TargetedSubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!req.id || !req.slot) return;
    let payload: Record<string, unknown> = {};
    if (req.slot === "ssh") {
      if (!f.sshKey && /-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----/.test(f.sshCred)) {
        return fail("vault-ssh-credential", "检测到 SSH 私钥缺少换行符，请粘贴保留原始换行的完整多行私钥。");
      }
      if (!f.sshKey && hasSSHPrivateKeyHeader(f.sshCred)) return fail("vault-ssh-credential", "请在凭据栏粘贴完整的 SSH 私钥。");
      const spec = parseSSHAddressSpec(f.sshHost.trim());
      if (!f.sshHost.trim() || !spec.validPort || !spec.host) {
        return fail("vault-ssh-host", !spec.validPort ? "SSH 端口须为 1–65535 的整数。" : "请输入有效的服务器地址。");
      }
      if (!f.sshKey && !f.sshCred.trim()) return fail("vault-ssh-credential", "请输入服务器密码或粘贴 SSH 私钥。");
      patch({ sshHost: spec.normalized || spec.host });
      payload = {
        host: spec.host,
        username: spec.username,
        ssh_port: spec.port,
        ...(f.sshKey ? { private_key: f.sshKey, ...(f.sshPassphrase ? { passphrase: f.sshPassphrase } : {}) } : { password: f.sshCred }),
      };
    } else if (req.slot === "tencent_api") {
      if (!f.tcId.trim()) return fail("vault-tencent-id", "请输入腾讯云只读子账号 SecretId。");
      if (!f.tcKey.trim()) return fail("vault-tencent-key", "请输入腾讯云只读子账号 SecretKey。");
      payload = { secret_id: f.tcId.trim(), secret_key: f.tcKey.trim() };
    } else if (req.slot === "webshare_isp") {
      if (!f.ispProxy.trim()) return fail("vault-isp-proxy", "请粘贴静态住宅代理串。");
      payload = { proxy_url: f.ispProxy.trim() };
    } else if (req.slot === "panel_auth") {
      if (!f.panelPw) return fail("vault-panel-password", "请输入管理面板密码。");
      payload = { dashboard_url: f.panelUrl.trim(), username: f.panelUser.trim() || "admin", password: f.panelPw };
    }

    await run(async () => {
      setStatus({ text: "正在存入本机内存…", kind: "", invalid: "" });
      try {
        const data = await requestJson<{ handle?: string; summary?: VaultSummary }>("/api/vault/submit", {
          method: "POST",
          body: { request_id: req.id, payload },
          timeoutMs: 15000,
        });
        clearSecrets();
        setReq((r) => ({ ...r, visible: false }));
        setDone({ handle: data.handle || "", summary: formatSummary(req.slot, data.summary) });
        setStatus({ text: "", kind: "", invalid: "" });
        setTimeout(() => doneRef.current?.focus(), 0);
      } catch (err) {
        const e2 = err as Error & { data?: { code?: string } };
        if (e2.data?.code === "INVALID_KEY" && f.sshKey) patch({ needPassphrase: true });
        setStatus({ text: e2.message || "提交未成功，请核对输入。", kind: "error", invalid: "" });
      } finally {
        payload = {};
      }
    });
  }

  async function onCancel() {
    if (!req.id) return;
    await run(async () => {
      clearSecrets();
      try {
        await requestJson("/api/vault/cancel", { method: "POST", body: { request_id: req.id }, timeoutMs: 15000 });
        setReq((r) => ({ ...r, visible: false }));
        setStatus({ text: "已取消本次输入，内存未保存任何凭据。", kind: "", invalid: "" });
      } catch (err) {
        setStatus({ text: err instanceof Error ? err.message : "取消失败。", kind: "error", invalid: "" });
      }
    });
  }

  const ispParsed = f.ispProxy.trim() ? parseWebshareProxy(f.ispProxy) : null;
  const ws = webshare_isp;

  return (
    <main>
      <header>
        <div class="brand">
          <BrandMark />
          <span class="brand-title">OwnLine</span>
        </div>
        <span class="vault-badge">本机安全输入</span>
      </header>

      <div class="stage-card">
        <p id="vault-status" data-kind={status.kind || undefined} role="status" hidden={!status.text}>
          {status.text}
        </p>

        <section id="vault-card" hidden={!req.visible}>
          <h1>
            <Icon name="lock" />
            <span>{req.slot ? TITLES[req.slot] : "本机安全凭据输入"}</span>
          </h1>
          {req.ctx && <p class="vault-context">{req.ctx}</p>}
          <p class="field-note">凭据仅存入本机 OwnLine 进程内存，绝不落盘、绝不进入对话日志，用完即焚。</p>

          <form id="vault-form" noValidate autocomplete="off" onSubmit={onSubmit}>
            <div id="slot-ssh" hidden={req.slot !== "ssh"}>
              <label for="vault-ssh-host">服务器地址（支持 IPv4、user@host:port 或粘贴整段信息）</label>
              <input
                id="vault-ssh-host"
                type="text"
                autocomplete="off"
                spellcheck={false}
                placeholder="root@203.0.113.10:22"
                aria-describedby="vault-ssh-host-hint"
                value={f.sshHost}
                aria-invalid={status.invalid === "vault-ssh-host" ? "true" : undefined}
                onInput={(e) => handleSshHostInput(e.currentTarget.value)}
              />
              <p id="vault-ssh-host-hint" class="field-note">默认用户名 root、端口 22；GCP、Oracle Cloud、腾讯云 Ubuntu 镜像请填写 ubuntu@IP。</p>
              <label for="vault-ssh-credential">服务器密码或 SSH 私钥</label>
              <SecretInput
                id="vault-ssh-credential"
                required={!f.sshKey}
                multiline
                rows={1}
                placeholder={f.sshKey ? "已检测到 SSH 私钥" : "输入密码或粘贴整段 SSH 私钥"}
                value={f.sshCred}
                invalid={status.invalid === "vault-ssh-credential"}
                onInput={handleSshCredInput}
              />
              <div id="vault-ssh-key-status" class="key-status-row" hidden={!f.sshKey}>
                <span>已检测到 SSH 私钥</span>
                <button type="button" class="text-button" onClick={clearSshKey}>清除私钥</button>
              </div>
              {f.needPassphrase && (
                <div id="vault-ssh-passphrase-wrap">
                  <label for="vault-ssh-passphrase">SSH 私钥口令</label>
                  <SecretInput id="vault-ssh-passphrase" value={f.sshPassphrase} onInput={(v) => patch({ sshPassphrase: v })} />
                </div>
              )}
            </div>

            <div id="slot-tencent_api" hidden={req.slot !== "tencent_api"}>
              <label for="vault-tencent-id">腾讯云只读子账号 SecretId</label>
              <input
                id="vault-tencent-id"
                type="text"
                autocomplete="off"
                spellcheck={false}
                value={f.tcId}
                aria-invalid={status.invalid === "vault-tencent-id" ? "true" : undefined}
                onInput={(e) => patch({ tcId: e.currentTarget.value })}
              />
              <label for="vault-tencent-key">SecretKey</label>
              <SecretInput
                id="vault-tencent-key"
                value={f.tcKey}
                invalid={status.invalid === "vault-tencent-key"}
                onInput={(v) => patch({ tcKey: v })}
              />
            </div>

            <div id="slot-webshare_isp" hidden={req.slot !== "webshare_isp"}>
              <label for="vault-isp-proxy">静态住宅代理串（ip:port:user:pass 或 socks5://）</label>
              <SecretInput
                id="vault-isp-proxy"
                placeholder="ip:port:user:pass"
                value={f.ispProxy}
                invalid={status.invalid === "vault-isp-proxy"}
                onInput={(v) => patch({ ispProxy: v })}
              />
              {ispParsed && (
                <p class="field-note">
                  已识别：{ispParsed.type}://{ispParsed.server}:{ispParsed.server_port}
                </p>
              )}
              <details id="vault-webshare-guide" class="guide-disclosure">
                <summary>如何获取 Webshare Static Residential 静态住宅 IP？</summary>
                <div class="guide-body">
                  <p>
                    推荐 <a href={ws.url} target="_blank" rel="noopener noreferrer">{ws.name}</a>（{ws.cost_range}）：{ws.select_hint}
                    。可前往 <a href={ws.purity_check_url} target="_blank" rel="noopener noreferrer">{ws.purity_check_url}</a> 核验纯净度，粘贴格式支持 <code>ip:port:user:pass</code>。
                  </p>
                </div>
              </details>
            </div>

            <div id="slot-panel_auth" hidden={req.slot !== "panel_auth"}>
              <label for="vault-panel-url">控制台地址（验证或设备接入时必填）</label>
              <input id="vault-panel-url" type="url" value={f.panelUrl} onInput={(e) => patch({ panelUrl: e.currentTarget.value })} />
              <label for="vault-panel-user">登录用户名</label>
              <input id="vault-panel-user" type="text" autocomplete="off" value={f.panelUser} onInput={(e) => patch({ panelUser: e.currentTarget.value })} />
              <label for="vault-panel-password">登录密码</label>
              <SecretInput
                id="vault-panel-password"
                value={f.panelPw}
                invalid={status.invalid === "vault-panel-password"}
                onInput={(v) => patch({ panelPw: v })}
              />
            </div>

            <div class="actions">
              <button id="vault-submit" type="submit" disabled={busy}>
                <Icon name="shield" size={15} />
                <span>仅存入本机内存</span>
              </button>
              <button id="vault-cancel" type="button" class="secondary" disabled={busy} onClick={() => void onCancel()}>
                取消
              </button>
            </div>
          </form>
        </section>

        <section id="vault-done" hidden={!done}>
          <h2 ref={doneRef} tabIndex={-1}>
            <Icon name="check" />
            <span>凭据已安全存入本机内存</span>
          </h2>
          <p class="field-note">{done?.summary}</p>
          <p class="field-note">
            句柄编号：<code id="vault-handle-out">{done?.handle}</code>{" "}
            <button
              type="button"
              class="secondary"
              onClick={() => done?.handle && void copyText(done.handle)}
            >
              复制句柄
            </button>
          </p>
        </section>
      </div>
    </main>
  );
}
