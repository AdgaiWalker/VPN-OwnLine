import type { JSX } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import {
  MISSING_GUIDES,
  compileOwnlineAiBrief,
  copyText,
  hasSSHPrivateKeyHeader,
  isSSHPrivateKeyEncrypted,
  parseSSHAddressSpec,
  parseServerBundle,
  requestJson,
} from "@ownline/core-sdk";
import { ai_prompts, tencent_cam_note } from "@ownline/core-sdk/src/generated/onboarding.json";
import { BrandMark, Icon, SecretInput, useAsyncAction, useImeGuardEffect } from "@ownline/ui-kit";
import {
  ConfirmationPanel,
  FingerprintPanel,
  PreviewPanel,
  ProgressAndDeliveryPanel,
} from "./LocalSetupPanels";
import type { JobStatus } from "./LocalSetupPanels";

interface TencentInstance {
  name: string;
  ip: string;
  region: string;
  product?: string;
}

type SetupViewMode = "preview" | "connect" | "fingerprint" | "confirm" | "job" | "stopped";

const STATUS_UNAVAILABLE =
  "无法获取本地任务状态，页面将在 3 秒后重试。请检查启动窗口，安装可能仍在运行，不要重复安装。";

const USER_AI_PROMPT = ai_prompts.user_setup_prompt || "";

export function LocalSetupApp() {
  useImeGuardEffect();
  const [view, setView] = useState<SetupViewMode>("preview");
  const [cvmMode, setCvmMode] = useState(false);
  const [status, setStatus] = useState<{ text: string; kind: "" | "error"; guide?: string }>({ text: "", kind: "" });
  const [ssh, setSsh] = useState({ host: "", cred: "", key: "", passphrase: "", needPass: false, selectedName: "", selectedAddr: "" });
  const [tc, setTc] = useState<{ id: string; key: string; list: TencentInstance[] }>({ id: "", key: "", list: [] });
  const [checkState, setCheckState] = useState({ fp: "", token: "", target: "" });
  const [job, setJob] = useState<JobStatus | null>(null);
  const [diag, setDiag] = useState<{ events: string[]; updateText: string }>({ events: [], updateText: "" });
  const { busy, run } = useAsyncAction();
  const pollRef = useRef<ReturnType<typeof setInterval> | null>(null);

  const logEv = (msg: string) => setDiag((d) => ({ ...d, events: [...d.events.slice(-29), msg] }));

  useEffect(() => {
    const pollStatus = async () => {
      try {
        const s = await requestJson<JobStatus>("/api/status", { timeoutMs: 10000 });
        if (s.state && s.state !== "idle") {
          setJob(s);
          setView("job");
          if (s.state === "done" || s.state === "succeeded" || s.state === "failed") {
            if (pollRef.current) clearInterval(pollRef.current);
          }
        }
      } catch {
        setStatus((cur) => (cur.text ? cur : { text: STATUS_UNAVAILABLE, kind: "error" }));
      }
    };
    void pollStatus();
    return () => {
      if (pollRef.current) clearInterval(pollRef.current);
    };
  }, []);

  function startPollingJob() {
    if (pollRef.current) clearInterval(pollRef.current);
    const tick = async () => {
      try {
        const s = await requestJson<JobStatus>("/api/status", { timeoutMs: 10000 });
        setJob(s);
        if (s.state === "done" || s.state === "succeeded" || s.state === "failed") {
          if (pollRef.current) clearInterval(pollRef.current);
          pollRef.current = null;
        }
      } catch {
        setStatus({ text: STATUS_UNAVAILABLE, kind: "error" });
      }
    };
    void tick();
    pollRef.current = setInterval(tick, 2000);
  }

  function onHostInput(val: string) {
    const b = parseServerBundle(val);
    if (b.isBundle) {
      setSsh((s) => ({
        ...s,
        host: b.normalizedAddress || b.host,
        ...(b.privateKey ? { key: b.privateKey, cred: "", needPass: isSSHPrivateKeyEncrypted(b.privateKey) } : {}),
        ...(!b.privateKey && b.password ? { cred: b.password } : {}),
      }));
      return;
    }
    setSsh((s) => ({ ...s, host: val }));
  }

  function onCredInput(val: string) {
    if (hasSSHPrivateKeyHeader(val)) {
      setSsh((s) => ({ ...s, key: val, cred: "", needPass: isSSHPrivateKeyEncrypted(val) }));
    } else {
      setSsh((s) => ({ ...s, cred: val }));
    }
  }

  async function runCheck(trustFingerprint = "") {
    const spec = parseSSHAddressSpec(ssh.host.trim());
    if (!spec.host || !spec.validPort) {
      setStatus({ text: !spec.validPort ? "SSH 端口须为 1–65535 的整数。" : "请填写有效的服务器公网 IPv4 地址。", kind: "error", guide: "missing_host" });
      return;
    }
    if (!ssh.key && !ssh.cred.trim()) {
      setStatus({ text: "请输入服务器密码或粘贴 SSH 私钥。", kind: "error", guide: "missing_pwd" });
      return;
    }

    await run(async () => {
      setStatus({ text: "正在连接服务器并预检环境...", kind: "" });
      logEv(`check ${spec.username}@${spec.host}:${spec.port}`);
      try {
        const res = await requestJson<{
          check_token?: string;
          result?: { username?: string; address?: string; ssh_port?: number; os?: string; version?: string };
        }>("/api/check", {
          method: "POST",
          timeoutMs: 90000,
          body: {
            host: spec.host,
            username: spec.username,
            ssh_port: spec.port,
            ...(ssh.key ? { private_key: ssh.key, ...(ssh.passphrase ? { passphrase: ssh.passphrase } : {}) } : { password: ssh.cred }),
            ...(trustFingerprint ? { trusted_fingerprint: trustFingerprint } : {}),
          },
        });
        const r = res.result || {};
        setCheckState({
          fp: trustFingerprint,
          token: res.check_token || "",
          target: `${r.username || spec.username}@${r.address || spec.host}:${r.ssh_port || spec.port} (${r.os || "Linux"} ${r.version || ""})`.trim(),
        });
        setStatus({ text: "", kind: "" });
        setView("confirm");
      } catch (err) {
        const e2 = err as Error & { status?: number; data?: { code?: string; fingerprint?: string; message?: string } };
        if (e2.status === 409 && e2.data?.code === "HOST_KEY_CONFIRMATION" && e2.data.fingerprint) {
          setCheckState((c) => ({ ...c, fp: e2.data!.fingerprint! }));
          setStatus({ text: "", kind: "" });
          setView("fingerprint");
          return;
        }
        const guide = /timeout|refused/i.test(e2.message) ? "firewall" : /auth|password|key/i.test(e2.message) ? "auth" : undefined;
        setStatus({ text: e2.message || "预检失败，请核对连接信息。", kind: "error", guide });
      }
    });
  }

  async function onStartInstall() {
    await run(async () => {
      setStatus({ text: "正在启动安装任务...", kind: "" });
      try {
        await requestJson("/api/install", {
          method: "POST",
          body: { check_token: checkState.token },
          timeoutMs: 15000,
        });
        setSsh((s) => ({ ...s, cred: "", key: "", passphrase: "" }));
        setStatus({ text: "", kind: "" });
        setView("job");
        startPollingJob();
      } catch (err) {
        setStatus({ text: err instanceof Error ? err.message : "启动安装失败。", kind: "error" });
      }
    });
  }

  async function onTencentSubmit(e: JSX.TargetedSubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!tc.id.trim() || !tc.key.trim()) {
      setStatus({ text: "请输入腾讯云只读子账号 SecretId 与 SecretKey。", kind: "error", guide: "tc_subaccount" });
      return;
    }
    await run(async () => {
      setStatus({ text: "正在查询腾讯云实例...", kind: "" });
      try {
        const res = await requestJson<{ instances?: TencentInstance[] }>("/api/tencent/instances", {
          method: "POST",
          body: { secret_id: tc.id.trim(), secret_key: tc.key.trim() },
          timeoutMs: 90000,
        });
        const list = res.instances || [];
        setTc((cur) => ({ ...cur, id: "", key: "", list }));
        if (list.length === 1) {
          selectTencentInstance(list[0]);
        } else if (list.length === 0) {
          setStatus({ text: "未发现可用实例，请检查子账号只读权限或切回 SSH 手动填写。", kind: "error", guide: "tc_subaccount" });
        } else {
          setStatus({ text: `发现 ${list.length} 台实例，请选择一台继续。`, kind: "" });
        }
      } catch (err) {
        setStatus({ text: err instanceof Error ? err.message : "查询腾讯云失败。", kind: "error", guide: "tc_subaccount" });
      }
    });
  }

  function selectTencentInstance(inst: TencentInstance) {
    setSsh((s) => ({ ...s, host: inst.ip, selectedName: inst.name, selectedAddr: `${inst.ip} · ${inst.region}` }));
    setCvmMode(false);
    setStatus({ text: "", kind: "" });
  }

  async function onCheckUpdate() {
    try {
      const res = await requestJson<{ message?: string; latest?: string }>("/api/update", { timeoutMs: 15000 });
      setDiag((d) => ({ ...d, updateText: res.message || res.latest || "当前已是最新版本" }));
    } catch {
      setDiag((d) => ({ ...d, updateText: "暂无法检查更新" }));
    }
  }

  async function onQuit() {
    await requestJson("/api/quit", { method: "POST", body: {}, timeoutMs: 5000 }).catch(() => {});
    setView("stopped");
  }

  const activeGuide = status.guide ? MISSING_GUIDES[status.guide] : null;

  return (
    <main>
      <header class="header-bar">
        <div class="brand">
          <BrandMark />
          <span class="brand-title">OwnLine</span>
        </div>
        <span id="header-stage-label" class="muted small">
          {view === "preview" ? "" : view === "job" ? "安装进度" : "服务器配置"}
        </span>
      </header>

      <PreviewPanel hidden={view !== "preview"} aiPrompt={USER_AI_PROMPT} onStart={() => setView("connect")} />

      <section id="connection-intro" hidden={view !== "connect"}>
        <div class="actions" style="justify-content:space-between;margin-bottom:12px">
          <button id="back-to-preview" type="button" class="text-button" onClick={() => setView("preview")}>
            <Icon name="arrow-left" size={14} />
            <span>返回</span>
          </button>
          <div id="connection-methods" class="method-tabs">
            <button id="method-ssh" type="button" class={!cvmMode ? "active" : ""} onClick={() => setCvmMode(false)}>
              <Icon name="server" size={14} />
              <span>SSH 直连</span>
            </button>
            <button id="method-cvm" type="button" class={cvmMode ? "active" : ""} onClick={() => setCvmMode(true)}>
              <Icon name="cloud" size={14} />
              <span>腾讯云自动读取</span>
            </button>
          </div>
        </div>
      </section>

      <form
        id="connection"
        method="post"
        noValidate
        autocomplete="off"
        hidden={view !== "connect" || cvmMode}
        onSubmit={(e) => { e.preventDefault(); void runCheck(); }}
      >
        <fieldset id="connection-fields" aria-label="连接信息">
          <label id="server-address" for="setup-host">
            服务器地址
            <input
              id="setup-host"
              name="host"
              required
              placeholder="公网 IPv4，如 203.0.113.10"
              autocomplete="off"
              autocapitalize="none"
              spellcheck={false}
              value={ssh.host}
              onInput={(e) => onHostInput(e.currentTarget.value)}
            />
          </label>
          <div id="selected-instance" class="target-card" hidden={!ssh.selectedName}>
            <div>
              <strong id="selected-name">{ssh.selectedName}</strong>{" "}
              <span id="selected-address" class="muted small">{ssh.selectedAddr}</span>
            </div>
            <button id="change-instance" type="button" class="text-button" onClick={() => { setSsh((s) => ({ ...s, selectedName: "", selectedAddr: "" })); setCvmMode(true); }}>
              更换实例
            </button>
          </div>
          <label for="ssh-credential" class="secret-label">服务器密码或 SSH 私钥</label>
          <SecretInput id="ssh-credential" name="password" required placeholder={ssh.key ? "已检测到 SSH 私钥" : "输入密码或粘贴整段 SSH 私钥"} value={ssh.cred} onInput={onCredInput} />
          <div id="ssh-passphrase-wrap" hidden={!ssh.needPass}>
            <label for="ssh-passphrase">私钥口令</label>
            <SecretInput id="ssh-passphrase" value={ssh.passphrase} onInput={(v) => setSsh((s) => ({ ...s, passphrase: v }))} />
          </div>
          <div class="actions">
            <button id="check" type="submit" class="primary" disabled={busy}>{busy ? "正在预检..." : "连接并预检"}</button>
          </div>
        </fieldset>
      </form>

      <section id="tencent" hidden={view !== "connect" || !cvmMode}>
        <form id="tencent-credentials" noValidate autocomplete="off" onSubmit={(e) => void onTencentSubmit(e)}>
          <fieldset id="tencent-fields" aria-label="腾讯云只读子账号">
            <p class="small muted">{tencent_cam_note}</p>
            <label for="tencent-secret-id">SecretId</label>
            <input id="tencent-secret-id" type="text" autocomplete="off" spellcheck={false} value={tc.id} onInput={(e) => setTc((c) => ({ ...c, id: e.currentTarget.value }))} />
            <label for="tencent-secret-key">SecretKey</label>
            <SecretInput id="tencent-secret-key" value={tc.key} onInput={(v) => setTc((c) => ({ ...c, key: v }))} />
            <div class="actions">
              <button id="tencent-read" type="submit" class="primary" disabled={busy}>{busy ? "正在读取..." : "读取服务器列表"}</button>
            </div>
          </fieldset>
        </form>
        <div id="tencent-results" hidden={tc.list.length === 0}>
          <h3 id="tencent-results-title">选择要安装的实例</h3>
          <div id="tencent-instances">
            {tc.list.map((inst) => (
              <button key={`${inst.ip}-${inst.name}`} type="button" class="target-card" onClick={() => selectTencentInstance(inst)}>
                <strong>{inst.name}</strong>
                <span class="small muted">{inst.ip} · {inst.region}</span>
              </button>
            ))}
          </div>
        </div>
      </section>

      <FingerprintPanel hidden={view !== "fingerprint"} fingerprint={checkState.fp} busy={busy} onTrust={() => void runCheck(checkState.fp)} onReject={() => setView("connect")} />
      <ConfirmationPanel hidden={view !== "confirm"} target={checkState.target} busy={busy} onInstall={() => void onStartInstall()} onEdit={() => setView("connect")} />
      <ProgressAndDeliveryPanel hidden={view !== "job"} job={job} />

      <p id="status" class={status.kind === "error" ? "error" : "muted"} role="status" hidden={!status.text}>{status.text}</p>

      {activeGuide && (
        <div id="missing-guidance" class="guide-box">
          <strong>{activeGuide.zhTitle}</strong>
          <p class="small muted">{activeGuide.zhBody}</p>
          <button
            id="copy-ssh-prompt"
            type="button"
            class="secondary"
            onClick={() => void copyText(compileOwnlineAiBrief(status.guide || "cloud_general", { surface: "local_setup" })).then((ok) => logEv(ok ? "copied_ai_brief" : "copy_failed"))}
          >
            复制排障提示词给 AI
          </button>
        </div>
      )}

      {view === "stopped" && <p class="small muted">本地向导服务已关闭，可以安全关闭此标签页。</p>}

      <details id="setup-diagnostics" class="guide-box">
        <summary>查看连接诊断</summary>
        <pre id="setup-events" class="code-box">{diag.events.join("\n") || "暂无事件"}</pre>
      </details>

      <footer class="footer-bar">
        <button id="check-update" type="button" class="text-button" onClick={() => void onCheckUpdate()}>
          <Icon name="refresh" size={14} /><span>检查更新</span>
        </button>
        <span id="update-status" class="small muted">{diag.updateText}</span>
        <button id="quit" type="button" class="text-button" onClick={() => void onQuit()}>关闭本地服务</button>
      </footer>
    </main>
  );
}
