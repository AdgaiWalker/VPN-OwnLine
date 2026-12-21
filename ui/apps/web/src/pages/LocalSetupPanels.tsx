import { useState } from "preact/hooks";
import { copyText } from "@ownline/core-sdk";
import { vps_options } from "@ownline/core-sdk/src/generated/onboarding.json";
import { Icon } from "@ownline/ui-kit";

interface JobStage {
  label: string;
  state: string;
  elapsed_seconds?: number;
}

export interface JobStatus {
  state: string;
  stage?: string;
  stage_label?: string;
  elapsed_seconds?: number;
  stages?: JobStage[];
  message?: string;
  delivery?: { dashboard_url?: string; https_ok?: boolean; login_ok?: boolean; subscription_ok?: boolean; can_collect?: boolean };
}

function fmtDur(sec?: number): string {
  const v = Math.max(0, Math.floor(Number(sec) || 0));
  return v >= 60 ? `${Math.floor(v / 60)} 分 ${v % 60} 秒` : `${v} 秒`;
}

export function PreviewPanel({
  hidden,
  aiPrompt,
  onStart,
}: {
  hidden: boolean;
  aiPrompt: string;
  onStart: () => void;
}) {
  const [copyMsg, setCopyMsg] = useState("");
  return (
    <section id="experience-preview" class="experience-preview" hidden={hidden}>
      <h1 id="preview-title">OwnLine</h1>
      <p id="preview-subtitle" class="field-note">连接你的云服务器，自动部署个人加密网络并签发 HTTPS 证书。</p>
      <button id="start-setup" type="button" onClick={onStart}>
        <Icon name="zap" size={16} />
        <span>连接我的服务器</span>
      </button>
      <div class="preview-quiet-links">
        <button id="preview-copy-link" type="button" class="text-button" onClick={onStart}>
          <Icon name="copy" size={14} />
          <span>复制链接</span>
        </button>
        <button id="preview-qr-link" type="button" class="text-button" onClick={onStart}>
          <Icon name="qr" size={14} />
          <span>扫码连接</span>
        </button>
        <button
          id="preview-ai-prompt"
          type="button"
          class="text-button"
          onClick={() => void copyText(aiPrompt).then((ok) => setCopyMsg(ok ? "已复制 AI 提示词" : "请手动复制"))}
        >
          <Icon name="terminal" size={14} />
          <span>复制 AI 提示词</span>
        </button>
      </div>

      <div id="user-ai-strip" class="ai-helper-strip" hidden={!copyMsg}>
        <pre id="user-ai-prompt" hidden>{aiPrompt}</pre>
        <button
          id="copy-user-ai-prompt"
          type="button"
          class="secondary"
          onClick={() => void copyText(aiPrompt).then((ok) => setCopyMsg(ok ? "已复制 AI 提示词" : "请手动复制"))}
        >
          <Icon name="copy" size={14} />
          <span>复制提示词发给我的 AI</span>
        </button>
        <span id="user-ai-copy-status" class="field-note" role="status">{copyMsg}</span>
      </div>

      <details id="no-server-guide" class="guide-disclosure">
        <summary>还没有服务器？查看推荐方案</summary>
        <div class="guide-body">
          <ul class="guide-list">
            {vps_options.map((v) => (
              <li key={v.name}>
                <a href={v.url} target="_blank" rel="noopener noreferrer">{v.name}</a> — {v.cost_range}（{v.note}）
              </li>
            ))}
          </ul>
        </div>
      </details>
    </section>
  );
}

function formatHostKeyType(raw?: string): string {
  const s = (raw || "").trim();
  if (!s) return "";
  const low = s.toLowerCase();
  if (low.includes("ed25519")) return "ED25519";
  if (low.includes("ecdsa")) return "ECDSA";
  if (low.includes("rsa")) return "RSA";
  return s.toUpperCase();
}

export function FingerprintPanel({
  hidden,
  fingerprint,
  hostKeyType,
  target,
  busy,
  onTrust,
  onReject,
}: {
  hidden: boolean;
  fingerprint: string;
  hostKeyType?: string;
  target?: string;
  busy: boolean;
  onTrust: () => void;
  onReject: () => void;
}) {
  const algo = formatHostKeyType(hostKeyType);
  return (
    <section id="fingerprint" hidden={hidden}>
      <h2 id="fingerprint-title">
        <Icon name="shield" size={18} />
        <span>首次连接服务器，请核对主机指纹</span>
      </h2>
      {(target || algo) && (
        <p id="fingerprint-meta" class="field-note">
          {target && <span id="fingerprint-target">{target}</span>}
          {target && algo && " · "}
          {algo && <span id="fingerprint-key-type">{`算法：${algo}`}</span>}
        </p>
      )}
      <p class="field-note">可在云控制台查看主机指纹，或在终端执行 ssh-keyscan 比对（不同算法指纹值不同）。</p>
      <pre id="fingerprint-value">{fingerprint}</pre>
      <div class="actions">
        <button id="trust-host" type="button" disabled={busy} onClick={onTrust}>信任并继续</button>
        <button id="reject-host" type="button" class="secondary" disabled={busy} onClick={onReject}>取消返回</button>
      </div>
    </section>
  );
}

export function ConfirmationPanel({
  hidden,
  target,
  busy,
  onInstall,
  onEdit,
}: {
  hidden: boolean;
  target: string;
  busy: boolean;
  onInstall: () => void;
  onEdit: () => void;
}) {
  return (
    <section id="confirmation" hidden={hidden}>
      <h2 id="confirmation-title">
        <Icon name="check" size={18} />
        <span>预检通过，确认开始安装</span>
      </h2>
      <div id="target" class="target-card"><strong>{target}</strong></div>
      <p id="install-scope" class="field-note">
        将安装 sing-box、Caddy 与 OwnLine 控制面，自动生成 sslip.io 域名并签发 HTTPS 证书。请确认云防火墙已放行 22/80/443/8443 TCP 与 443 UDP 端口。
      </p>
      <div class="actions">
        <button id="install" type="button" disabled={busy} onClick={onInstall}>开始安装</button>
        <button id="edit-connection" type="button" class="secondary" disabled={busy} onClick={onEdit}>修改信息</button>
      </div>
    </section>
  );
}

export function ProgressAndDeliveryPanel({
  hidden,
  job,
  onCollect,
}: {
  hidden: boolean;
  job: JobStatus | null;
  onCollect: () => Promise<unknown>;
}) {
  const [notice, setNotice] = useState("");
  const url = job?.delivery?.dashboard_url || "";
  const attention = job?.state === "attention" || job?.state === "failed";
  async function openDelivery() {
    try {
      await onCollect();
      setNotice("请在本机新打开的页面领取初始密码。");
    } catch {
      setNotice("无法打开领取页。请在有浏览器的本机重试，暂时不要关闭安装服务。");
    }
  }
  const isDone = job?.state === "done" || job?.state === "succeeded";
  const stageLabel = job?.stage_label || job?.stage || "";
  const summaryText = job?.message && job.message !== stageLabel ? job.message : (!stageLabel ? "正在执行部署阶段..." : "");

  return (
    <section id="progress" hidden={hidden}>
      <h2 id="progress-title">{attention ? "安装需要核对" : isDone ? "安装已完成" : "正在安装 OwnLine..."}</h2>
      <p id="progress-summary" class="field-note" hidden={!summaryText}>{summaryText}</p>
      <div class="field-note">
        <span id="progress-stage">{stageLabel ? (isDone ? `已完成阶段：${stageLabel}` : stageLabel) : ""}</span>
        {stageLabel && job?.elapsed_seconds != null && " · "}
        <span id="progress-time">{job?.elapsed_seconds != null ? `总耗时 ${fmtDur(job.elapsed_seconds)}` : ""}</span>
      </div>
      <ul id="progress-stages" class="guide-list">
        {(job?.stages || []).map((st) => (
          <li key={st.label} data-state={st.state}>
            <span>{st.label}</span>
            {st.elapsed_seconds != null && <span> {fmtDur(st.elapsed_seconds)}</span>}
          </li>
        ))}
      </ul>
      <div id="delivery" hidden={!job?.delivery}>
        <h3 id="delivery-title">{isDone ? "管理后台已就绪" : "保留安装结果，请勿重复安装"}</h3>
        <p class="field-note">
          HTTPS {job?.delivery?.https_ok ? "已验证" : "待验证"} · 登录 {job?.delivery?.login_ok ? "已验证" : "待验证"} · 订阅 {job?.delivery?.subscription_ok ? "已验证" : "待验证"}
        </p>
        {url && <p class="field-note">{url}</p>}
        <div class="actions">
          {job?.delivery?.can_collect && <button id="reveal" type="button" onClick={() => void openDelivery()}>领取初始密码</button>}
          {url && job?.delivery?.https_ok && (
            <a id="dashboard" class="primary-link" href={url} target="_blank" rel="noopener noreferrer">
              <Icon name="external-link" size={15} />
              <span>打开管理后台</span>
            </a>
          )}
        </div>
        <p class="field-note" role="status">{notice}</p>
      </div>
      <div id="startup-fallback" hidden={!isDone || Boolean(url)}>
        <p class="field-note">安装已完成，但未检测到自动返回的控制台地址，请查看启动窗口或终端输出。</p>
      </div>
    </section>
  );
}
