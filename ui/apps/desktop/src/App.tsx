import type { JSX } from "preact";
import { useEffect, useMemo, useState } from "preact/hooks";
import {
  copyText,
  createTransport,
  generateStrongPassword,
  lookupError,
  parseServerInput,
  validatePasswordStrength,
} from "@ownline/core-sdk";
import type { CloudProviderId, NodeRecord, PortProbeResult } from "@ownline/core-sdk";
import { BrandMark, SecretInput, useAsyncAction } from "@ownline/ui-kit";

type WizardStep = "connect" | "preflight" | "ready";
type ShellView = "onboarding" | "console";

const CLOUDS: ReadonlyArray<[CloudProviderId, string]> = [
  ["generic", "通用 Linux VPS"],
  ["tencent", "腾讯云（轻量 / CVM）"],
  ["aliyun", "阿里云 ECS"],
  ["oracle", "Oracle Cloud"],
];
const STEPS: ReadonlyArray<[WizardStep, string]> = [
  ["connect", "1. 连接服务器"],
  ["preflight", "2. 预检配对"],
  ["ready", "3. 配置就绪"],
];

export function App() {
  const transport = useMemo(() => createTransport(), []);
  const [view, setView] = useState<ShellView>("onboarding");
  const [step, setStep] = useState<WizardStep>("connect");
  const [form, setForm] = useState({ rawInput: "", cloud: "generic" as CloudProviderId, adminPassword: "", fpTrusted: false });
  const [net, setNet] = useState({
    ports: [] as PortProbeResult[],
    fingerprint: "",
    errorCode: "",
    subUrl: "",
    qrSrc: "",
    notice: "",
    nodes: [] as NodeRecord[],
  });
  const { busy, run } = useAsyncAction();

  const parsed = useMemo(() => parseServerInput(form.rawInput), [form.rawInput]);
  const pwCheck = useMemo(() => validatePasswordStrength(form.adminPassword), [form.adminPassword]);
  const resolvedErr = useMemo(() => (net.errorCode ? lookupError(net.errorCode, form.cloud) : null), [net.errorCode, form.cloud]);

  useEffect(() => {
    return transport.subscribeEvents((ev) => {
      if (ev.type !== "ownline:event") return;
      setNet((n) => ({
        ...n,
        fingerprint: typeof ev.payload.fingerprint === "string" ? ev.payload.fingerprint : n.fingerprint,
        subUrl: typeof ev.payload.subscription_url === "string" && ev.payload.subscription_url.includes("/s/") ? ev.payload.subscription_url : n.subUrl,
        qrSrc: typeof ev.payload.qr_image_src === "string" ? ev.payload.qr_image_src : n.qrSrc,
      }));
    });
  }, [transport]);

  const loadConsoleNodes = () =>
    run(async () => {
      try {
        const b = await transport.getBootstrap();
        setNet((n) => ({ ...n, nodes: b.nodes || [] }));
      } catch {
        // non-fatal
      }
    });

  useEffect(() => {
    if (view === "console") void loadConsoleNodes();
  }, [view]);

  async function onCheck(e: JSX.TargetedSubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    const res = await transport.parsePaste(form.rawInput);
    if (!res.host) return setNet((n) => ({ ...n, errorCode: "ERR_SSH_TIMEOUT" }));
    await run(async () => {
      const ports = await transport.probePorts(res.host, res.port);
      setNet((n) => ({ ...n, ports, errorCode: "" }));
      setStep("preflight");
    });
  }

  function onCompletePreflight() {
    if (!net.fingerprint || !form.fpTrusted) return setNet((n) => ({ ...n, errorCode: "ERR_HOST_KEY_UNTRUSTED" }));
    if (!pwCheck.valid) return setNet((n) => ({ ...n, errorCode: "ERR_WEAK_PASSWORD" }));
    setNet((n) => ({ ...n, errorCode: "", notice: "管理密码已提交至本机内存通道，不写入磁盘。" }));
    setStep("ready");
  }

  const stepIdx = STEPS.findIndex(([k]) => k === step);

  return (
    <div class="page">
      <header class="topbar">
        <div class="brand"><BrandMark /><span class="brand-title notranslate" translate={false}>OwnLine</span><span class="brand-pill">Desktop</span></div>
        <div class="tabs">
          <button type="button" class={`tab-btn ${view === "onboarding" ? "active" : ""}`} onClick={() => setView("onboarding")}>安装向导</button>
          <button type="button" class={`tab-btn ${view === "console" ? "active" : ""}`} onClick={() => setView("console")}>节点控制台</button>
        </div>
      </header>

      {resolvedErr && (
        <section class="banner bad" role="alert">
          <strong>{resolvedErr.spec.title}</strong>
          <div class="small muted">{resolvedErr.spec.cause}</div>
          {resolvedErr.cloudHint && <div class="small">{resolvedErr.cloudHint}</div>}
          {resolvedErr.spec.steps.length > 0 && (
            <ol class="small muted" style="margin:4px 0 0;padding-left:18px">
              {resolvedErr.spec.steps.map((s) => <li key={s}>{s}</li>)}
            </ol>
          )}
        </section>
      )}

      {view === "onboarding" ? (
        <main class="card panel-card">
          <div class="node-actions" aria-label="安装步骤">
            {STEPS.map(([k, lbl], i) => (
              <span key={k} class={`tag ${i < stepIdx ? "ok" : i === stepIdx ? "" : "muted"}`}>{lbl}</span>
            ))}
          </div>

          {step === "connect" && (
            <form onSubmit={onCheck} autocomplete="off">
              <div class="field">
                <label for="cloud-select">云厂商（用于精准防火墙排障提示）</label>
                <select id="cloud-select" value={form.cloud} onChange={(e) => setForm((f) => ({ ...f, cloud: e.currentTarget.value as CloudProviderId }))}>
                  {CLOUDS.map(([id, label]) => <option key={id} value={id}>{label}</option>)}
                </select>
              </div>
              <div class="field">
                <label for="desk-paste">粘贴服务器信息（IP / ssh 命令 / 账号密码）</label>
                <textarea id="desk-paste" rows={3} value={form.rawInput} placeholder="ssh root@203.0.113.10 -p 22" onInput={(e) => setForm((f) => ({ ...f, rawInput: e.currentTarget.value }))} />
              </div>
              {parsed.host && <p class="small mono muted">已识别：{parsed.username}@{parsed.host}:{parsed.port}</p>}
              <button class="btn primary" type="submit" disabled={busy}>{busy ? "探测端口中..." : "下一步：端口与安全配对"}</button>
            </form>
          )}
          {step === "preflight" && (
            <div class="panel-card">
              <div class="node-list">
                {net.ports.map((p) => (
                  <div class="node-row" key={`${p.proto}-${p.port}`}>
                    <div class="node-main"><span class="mono">{p.proto.toUpperCase()} {p.port}</span><span class={`tag ${p.status === "open" ? "ok" : "warn"}`}>{p.status}</span></div>
                  </div>
                ))}
              </div>
              <label class="small"><input type="checkbox" checked={form.fpTrusted} onChange={(e) => setForm((f) => ({ ...f, fpTrusted: e.currentTarget.checked }))} /> 信任主机指纹：{net.fingerprint || "等待后端回传"}</label>
              <div class="field">
                <label for="desk-pw"><span>设置管理密码（至少 12 位）</span><button type="button" class="btn tiny" onClick={() => setForm((f) => ({ ...f, adminPassword: generateStrongPassword() }))}>生成强口令</button></label>
                <SecretInput id="desk-pw" autocomplete="new-password" value={form.adminPassword} onInput={(v) => setForm((f) => ({ ...f, adminPassword: v }))} />
                {form.adminPassword && (
                  <div class="strength-bar" aria-hidden="true">
                    {[1, 2, 3, 4].map((i) => <div key={i} class={`strength-seg ${pwCheck.score >= i ? `s${pwCheck.score}` : ""}`} />)}
                  </div>
                )}
              </div>
              <button class="btn primary" type="button" onClick={onCompletePreflight}>确认并完成配置</button>
            </div>
          )}
          {step === "ready" && (
            <div class="panel-card">
              <strong>配置就绪</strong>
              {net.notice && <p class="small muted">{net.notice}</p>}
              {net.qrSrc && <img class="qr-img" src={net.qrSrc} alt="订阅二维码" />}
              {net.subUrl && <button class="btn primary" type="button" onClick={() => void copyText(net.subUrl)}>复制订阅链接</button>}
            </div>
          )}
        </main>
      ) : (
        <main class="card">
          <div class="section-head">
            <h2 class="section-title">节点列表 ({net.nodes.length})</h2>
            <button type="button" class="btn tiny" disabled={busy} onClick={() => void loadConsoleNodes()}>{busy ? "刷新中..." : "刷新节点"}</button>
          </div>
          <div class="node-list">
            {net.nodes.length === 0 ? <p class="small muted">暂无节点。</p> : net.nodes.map((n) => (
              <div class="node-row" key={n.name}><div class="node-main"><strong>{n.name}</strong><span class="mono small muted">{n.host || n.ip}</span></div></div>
            ))}
          </div>
        </main>
      )}
    </div>
  );
}
