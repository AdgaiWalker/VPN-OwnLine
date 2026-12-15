import type { JSX } from "preact";
import { useEffect, useMemo, useState } from "preact/hooks";
import {
  createTransport,
  generateStrongPassword,
  lookupError,
  parseServerInput,
  validatePasswordStrength,
} from "@ownline/core-sdk";
import type {
  CloudProviderId,
  NodeRecord,
  PortProbeResult,
  StatusSnapshot,
} from "@ownline/core-sdk";
import {
  CloudGuidePanel,
  ErrorCard,
  PasswordStrengthField,
  PortStatusList,
  QrConnectCard,
  StepRail,
} from "@ownline/ui-kit";
import type { StepItem } from "@ownline/ui-kit";

type WizardStep = "connect" | "preflight" | "ready";
type ShellView = "onboarding" | "console";

export function App() {
  const transport = useMemo(() => createTransport(), []);
  const [view, setView] = useState<ShellView>("onboarding");
  const [step, setStep] = useState<WizardStep>("connect");
  const [rawInput, setRawInput] = useState("");
  const [cloud, setCloud] = useState<CloudProviderId>("generic");
  const [ports, setPorts] = useState<PortProbeResult[]>([]);
  const [probing, setProbing] = useState(false);
  const [serverFingerprint, setServerFingerprint] = useState<string>("");
  const [fingerprintTrusted, setFingerprintTrusted] = useState(false);
  const [adminPassword, setAdminPassword] = useState("");
  const [errorCode, setErrorCode] = useState<string>("");
  const [deliveryNotice, setDeliveryNotice] = useState<string>("");
  const [subscriptionUrl, setSubscriptionUrl] = useState<string>("");
  const [qrImageSrc, setQrImageSrc] = useState<string>("");

  const [consoleNodes, setConsoleNodes] = useState<NodeRecord[]>([]);
  const [consoleStatus, setConsoleStatus] = useState<StatusSnapshot | null>(null);

  const parsed = useMemo(() => parseServerInput(rawInput), [rawInput]);
  const pwCheck = useMemo(() => validatePasswordStrength(adminPassword), [adminPassword]);
  const resolvedError = useMemo(() => (errorCode ? lookupError(errorCode, cloud) : null), [errorCode, cloud]);

  const blockedErrorCodes = useMemo(
    () =>
      ports
        .filter((p) => p.status !== "open" && p.error_code)
        .map((p) => p.error_code as string),
    [ports],
  );

  const steps: StepItem[] = [
    { id: "connect", label: "接入服务器", state: step === "connect" ? "active" : "done" },
    {
      id: "preflight",
      label: "端口与安全配对",
      state: step === "preflight" ? "active" : step === "ready" ? "done" : "pending",
    },
    { id: "ready", label: "完成并连接", state: step === "ready" ? "active" : "pending" },
  ];

  useEffect(() => {
    const unsub = transport.subscribeEvents((ev) => {
      if (ev.type !== "ownline:event") return;
      if (typeof ev.payload.fingerprint === "string" && ev.payload.fingerprint) {
        setServerFingerprint(ev.payload.fingerprint);
      }
      if (typeof ev.payload.subscription_url === "string" && ev.payload.subscription_url.includes("/s/")) {
        setSubscriptionUrl(ev.payload.subscription_url);
      }
      if (typeof ev.payload.qr_image_src === "string") {
        setQrImageSrc(ev.payload.qr_image_src);
      }
    });
    return unsub;
  }, [transport]);

  useEffect(() => {
    if (view !== "console") return;
    let active = true;
    transport
      .getBootstrap()
      .then((boot) => {
        if (!active) return;
        setConsoleNodes(Array.isArray(boot.nodes) ? boot.nodes : []);
        setConsoleStatus(boot.status || null);
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [view, transport]);

  async function runPortProbe(host: string, sshPort: number) {
    setProbing(true);
    try {
      const results = await transport.probePorts(host, sshPort);
      setPorts(results);
    } finally {
      setProbing(false);
    }
  }

  async function handleCheck(e: JSX.TargetedSubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    const res = await transport.parsePaste(rawInput);
    if (!res.host) {
      setErrorCode("ERR_SSH_TIMEOUT");
      return;
    }
    setErrorCode("");
    setServerFingerprint("");
    setFingerprintTrusted(false);
    setDeliveryNotice("");
    await runPortProbe(res.host, res.port);
    setStep("preflight");
  }

  function handleDeploy() {
    if (!pwCheck.valid) {
      setErrorCode("ERR_WEAK_PASSWORD");
      return;
    }
    if (!serverFingerprint) {
      setErrorCode("");
      setDeliveryNotice("当前为 P1 前置桌面 UI 壳层：真实 SSH 公钥指纹握手与远端装机将在 P1 接入 golang.org/x/crypto/ssh 后启用，不会伪造安装进度。");
      return;
    }
    if (!fingerprintTrusted) {
      setErrorCode("ERR_HOST_KEY_UNTRUSTED");
      return;
    }
    setErrorCode("");
    setStep("ready");
  }

  const endpoint = parsed.host ? `${parsed.host}:8443` : "尚未绑定节点";

  return (
    <main className="ownline-desktop-shell">
      <header className="ownline-card">
        <div className="ownline-qr-header">
          <div>
            <h1>OwnLine</h1>
            <p className="ownline-muted">个人专属节点桌面安装与轻量控制台</p>
          </div>
          <nav className="ownline-nav-tabs" aria-label="视图切换">
            <button
              type="button"
              className={view === "onboarding" ? "ownline-btn-primary" : "ownline-btn-secondary"}
              aria-pressed={view === "onboarding"}
              onClick={() => setView("onboarding")}
            >
              首装向导
            </button>
            <button
              type="button"
              className={view === "console" ? "ownline-btn-primary" : "ownline-btn-secondary"}
              aria-pressed={view === "console"}
              onClick={() => setView("console")}
            >
              轻控制台
            </button>
          </nav>
        </div>
        {view === "onboarding" && <StepRail steps={steps} />}
      </header>

      {view === "onboarding" && step === "connect" && (
        <section className="ownline-card">
          <form onSubmit={handleCheck} noValidate>
            <div className="ownline-field">
              <label htmlFor="paste-input">粘贴服务器连接信息（IP、端口、账号、密码或私钥）</label>
              <textarea
                id="paste-input"
                value={rawInput}
                onInput={(e) => setRawInput(e.currentTarget.value)}
                placeholder="直接粘贴云厂商发来的服务器信息，系统会自动识别字段（敏感凭据仅存本机内存）"
                rows={4}
              />
            </div>

            <div className="ownline-parsed-preview" role="status" aria-live="polite">
              <span>主机：{parsed.host || "待识别"}</span>
              <span>端口：{parsed.port}</span>
              <span>账号：{parsed.username}</span>
              <span>凭据：{parsed.has_secret ? "已识别（仅存内存）" : "待填写"}</span>
            </div>

            <div className="ownline-field">
              <label htmlFor="cloud-select">云厂商（用于端口放行指引）</label>
              <select
                id="cloud-select"
                value={cloud}
                onChange={(e) => setCloud(e.currentTarget.value as CloudProviderId)}
              >
                <option value="generic">通用云服务器</option>
                <option value="oracle">Oracle Cloud</option>
                <option value="tencent">腾讯云轻量</option>
                <option value="aliyun">阿里云</option>
              </select>
            </div>

            <div className="ownline-actions">
              <button type="submit" className="ownline-btn-primary" disabled={probing}>
                {probing ? "正在探测端口..." : "下一步：端口与安全检查"}
              </button>
            </div>
          </form>
        </section>
      )}

      {view === "onboarding" && step === "preflight" && (
        <>
          <section className="ownline-card">
            <div className="ownline-qr-header">
              <h2>1. 外部 5 端口可达性探测</h2>
              <button
                type="button"
                className="ownline-btn-secondary"
                disabled={probing || !parsed.host}
                onClick={() => runPortProbe(parsed.host, parsed.port)}
              >
                {probing ? "探测中..." : "重新探测"}
              </button>
            </div>
            <PortStatusList items={ports} />
          </section>

          {blockedErrorCodes.length > 0 && (
            <CloudGuidePanel
              provider={cloud}
              onProviderChange={setCloud}
              blockedErrorCodes={blockedErrorCodes}
            />
          )}

          <section className="ownline-card">
            <h2>2. 首次连接服务器身份配对（TOFU）</h2>
            {serverFingerprint ? (
              <>
                <p className="ownline-muted">
                  目标主机 {parsed.host}:{parsed.port} 的真实 SSH 公钥指纹如下，请核对归属本人：
                </p>
                <code className="ownline-fingerprint">{serverFingerprint}</code>
                <label className="ownline-checkbox-row">
                  <input
                    type="checkbox"
                    checked={fingerprintTrusted}
                    onChange={(e) => setFingerprintTrusted(e.currentTarget.checked)}
                  />
                  <span>我确认该服务器属于本人，信任并锁定此次 SSH 身份指纹</span>
                </label>
              </>
            ) : (
              <p className="ownline-muted" role="status">
                等待 P1 接入真实 SSH 握手（golang.org/x/crypto/ssh）以获取服务器真实公钥指纹；前端绝不基于 IP 生成模拟指纹。
              </p>
            )}
          </section>

          <section className="ownline-card">
            <h2>3. 设置管理面板强密码</h2>
            <PasswordStrengthField
              value={adminPassword}
              onChange={setAdminPassword}
              onGenerate={() => setAdminPassword(generateStrongPassword(16))}
            />
            {deliveryNotice && (
              <p className="ownline-muted" role="status" aria-live="polite">
                {deliveryNotice}
              </p>
            )}
            <div className="ownline-actions">
              <button type="button" className="ownline-btn-secondary" onClick={() => setStep("connect")}>
                返回修改连接
              </button>
              <button
                type="button"
                className="ownline-btn-primary"
                disabled={!pwCheck.valid}
                onClick={handleDeploy}
              >
                确认并开始部署
              </button>
            </div>
          </section>
        </>
      )}

      {view === "onboarding" && step === "ready" && (
        <section className="ownline-card">
          <h2>节点交付</h2>
          {subscriptionUrl ? (
            <QrConnectCard
              nodeName={parsed.host || "OwnLine 节点"}
              endpoint={endpoint}
              subscriptionUrl={subscriptionUrl}
              qrImageSrc={qrImageSrc || undefined}
            />
          ) : (
            <p className="ownline-muted" role="status">
              尚未收到服务端签发的真实订阅地址（/s/&lt;token&gt;），请先完成远端首装部署。
            </p>
          )}
        </section>
      )}

      {view === "console" && (
        <section className="ownline-card" aria-label="轻控制台概览">
          <div className="ownline-qr-header">
            <h2>已纳管节点（轻控制台）</h2>
            <span
              className="ownline-status-pill"
              data-state={consoleStatus?.service_active ? "ok" : "idle"}
              role="status"
            >
              {consoleStatus?.service_active ? "服务运行中" : "未绑定远端主控"}
            </span>
          </div>
          {consoleNodes.length === 0 ? (
            <p className="ownline-muted">
              当前未绑定远端节点，请先在「首装向导」中完成部署或等待 P1 接入主控会话。
            </p>
          ) : (
            <ul className="ownline-port-list">
              {consoleNodes.map((n) => (
                <li key={n.name} data-status={n.enabled ? "open" : "uncertain"}>
                  <span>{n.name} ({n.host}:{n.port})</span>
                  <span>{n.role} / {n.type}</span>
                </li>
              ))}
            </ul>
          )}
        </section>
      )}

      {resolvedError && <ErrorCard resolved={resolvedError} />}
    </main>
  );
}
