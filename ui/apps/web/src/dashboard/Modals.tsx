import { useEffect, useRef, useState } from "preact/hooks";
import { Icon, SecretInput, useAsyncAction } from "../kit";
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
} from "../sdk";
import { copyText, dashboardApi } from "./api";
import type { BillingCycleMode, BillingDirection, BillingMode, HostBillingRule, NetworkDiagResult } from "./api";
import { Sheet } from "./Sheet";
import { DevicePairing } from "./DevicePairing";
import {
  activeModal,
  billing,
  findBillingHost,
  hasUpdate,
  isNetworkFailure,
  logsText,
  nodes,
  notify,
  refreshBilling,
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
  const urlClass = `copy-box${revealUrl ? "" : " is-masked"}`;
  const clashEnc = url ? encodeURIComponent(`${url}?format=clash`) : "";
  const sr = { href: `shadowrocket://add/sub://${utf8ToBase64(url)}?remark=Evergreen`, icon: "/assets/icons/shadowrocket.svg", label: "导入 Shadowrocket" };
  const fl = { href: `flclash://install-config?url=${clashEnc}`, icon: "/assets/icons/flclash.svg", label: "导入 FL Clash" };
  const cl = { href: `clash://install-config?url=${clashEnc}`, icon: "/assets/icons/clash.svg", label: "导入 Clash / Mihomo" };
  const links = url ? (isIosClient() ? [sr, fl, cl] : [fl, cl, sr]).map((l, i) => ({ ...l, primary: i === 0 })) : [];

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
        <div class={urlClass} style="flex:1">{revealUrl ? url || "订阅链接未就绪" : maskSubUrl(url)}</div>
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
      <div class="client-links">
        {links.map((l) => (
          <a key={l.label} class={`btn${l.primary ? " primary" : ""}`} href={l.href}>
            <img class="client-icon" src={l.icon} width={16} height={16} alt="" aria-hidden="true" />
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
        <label for="relay-target-select">选择出口节点</label>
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
  const [sshUser, setSshUser] = useState("");
  const [sshPort, setSshPort] = useState("");
  const [sshPass, setSshPass] = useState("");
  const [sshKey, setSshKey] = useState("");
  const [hostKeyPrompt, setHostKeyPrompt] = useState<{ code: string; fingerprint: string; keyType: string; message: string; retry: (fp: string) => void } | null>(null);
  const { busy, run } = useAsyncAction();
  const curView = serverViews.value.find((s) => s.primary.name === nodeName);
  const curNode = curView?.primary || nodes.value.find((n) => n.name === nodeName);
  const curIsp = curView?.isp || curNode?.isp || null;
  const isRemote = Boolean(curNode && !curNode.local && curNode.source !== "external");
  const pendingApply = Boolean(curNode?.remote_apply?.pending_apply);
  const prevAppliedKey = `${curNode?.remote_apply?.config_sha256 || ""}|${curNode?.remote_apply?.applied_at || ""}`;
  const [aiOnly, setAiOnly] = useState<boolean>(curIsp?.server ? Boolean(curIsp.ai_only) : true);
  const parsed = parseWebshareProxy(raw);

  const attachOneTimeSSH = (body: Record<string, unknown>, confirmedFP?: string) => {
    if (!isRemote || (!sshPass && !sshKey.trim())) return body;
    const out: Record<string, unknown> = { ...body };
    if (sshUser.trim()) out.ssh_user = sshUser.trim();
    const p = Number(sshPort);
    if (sshPort.trim() && Number.isInteger(p) && p >= 1 && p <= 65535) out.ssh_port = p;
    if (sshPass) out.ssh_password = sshPass;
    if (sshKey.trim()) out.ssh_private_key = sshKey.trim();
    if (confirmedFP) out.ssh_fingerprint = confirmedFP;
    return out;
  };

  const applyPayload = (
    body: Record<string, unknown>,
    okMsg: string,
    manualMsg: (r: Record<string, unknown>) => string,
    failPrefix: string,
    confirmFn: (snapNodes: typeof nodes.value) => boolean,
    confirmedFP?: string,
  ) =>
    void run(async () => {
      try {
        setHostKeyPrompt(null);
        const res = await dashboardApi.postEditNode(attachOneTimeSSH({ name: nodeName, ...body }, confirmedFP));
        notify(syncApplied(res.config_sync) || res.config_sync === "unchanged" ? okMsg : manualMsg(res));
        await refreshBootstrap(true);
        onClose();
      } catch (err) {
        const errData = (err as { status?: number; data?: Record<string, unknown> })?.data;
        const errStatus = (err as { status?: number })?.status;
        if (
          errStatus === 409 &&
          errData &&
          (errData.code === "HOST_KEY_CONFIRMATION" || errData.code === "HOST_KEY_CHANGED") &&
          typeof errData.fingerprint === "string"
        ) {
          setHostKeyPrompt({
            code: String(errData.code),
            fingerprint: errData.fingerprint,
            keyType: String(errData.host_key_type || "SSH"),
            message: String(errData.error || "请确认服务器 SSH 指纹"),
            retry: (fp: string) => applyPayload(body, okMsg, manualMsg, failPrefix, confirmFn, fp),
          });
          return;
        }
        if (isNetworkFailure(err) && await waitForConfirmed((snap) => confirmFn(snap?.nodes || []))) {
          notify(`${okMsg}（连接重建后已确认）`);
          onClose();
          return;
        }
        notify(`${failPrefix}：${err instanceof Error ? err.message : String(err)}`);
      }
    });

  const isAppliedFresh = (cur: typeof curNode) => {
    if (!cur) return false;
    if (cur.local) return true;
    if (cur.remote_apply?.pending_apply) return false;
    const curKey = `${cur.remote_apply?.config_sha256 || ""}|${cur.remote_apply?.applied_at || ""}`;
    return Boolean(cur.remote_apply?.applied_at) && curKey !== prevAppliedKey;
  };

  const save = (e: Event) => {
    e.preventDefault();
    if (!parsed) return notify("请粘贴有效的 SOCKS5 / HTTP 住宅代理地址");
    applyPayload(
      { isp: { ...parsed, ai_only: aiOnly } },
      `已为 ${nodeName} 切换并生效家宽出口`,
      (res) => `已保存 ${nodeName} 的家宽配置，但远端尚未应用：${String(res.config_sync_reason || "请登录该节点手动应用")}`,
      "保存失败",
      (snapNodes) => {
        const cur = snapNodes.find((n) => n.name === nodeName);
        return Boolean(
          cur?.isp &&
            cur.isp.server === parsed.server &&
            (cur.isp.server_port || 0) === (parsed.server_port || 0) &&
            Boolean(cur.isp.ai_only) === aiOnly &&
            isAppliedFresh(cur),
        );
      },
    );
  };

  const saveSplitMode = (confirmedFP?: string) => applyPayload(
    pendingApply ? { isp_ai_only: aiOnly, retry_apply: true } : { isp_ai_only: aiOnly },
    `已将 ${nodeName} 切换为${aiOnly ? "仅 AI 走家宽" : "全局走家宽"}`,
    (res) => `已保存分流模式，但远端尚未应用：${String(res.config_sync_reason || "请登录该节点手动应用")}`,
    "保存分流失败",
    (snapNodes) => {
      const cur = snapNodes.find((n) => n.name === nodeName);
      return Boolean(cur?.isp && Boolean(cur.isp.ai_only) === aiOnly && isAppliedFresh(cur));
    },
    confirmedFP,
  );

  const clearIsp = () => applyPayload(
    { isp: null },
    `已移除 ${nodeName} 家宽挂载并重载生效`,
    () => `已移除 ${nodeName} 家宽挂载，但远端尚未应用`,
    "移除失败",
    (snapNodes) => {
      const cur = snapNodes.find((n) => n.name === nodeName);
      return Boolean(cur && !cur.isp && isAppliedFresh(cur));
    },
  );

  const hasOneTimeSSH = Boolean(sshPass || sshKey.trim());
  const canApplySplit = Boolean(curIsp?.server) && !raw.trim() && (aiOnly !== Boolean(curIsp?.ai_only) || pendingApply || hasOneTimeSSH);

  return (
    <form onSubmit={save}>
      {pendingApply && (
        <div class="card-subtle small text-warn" role="status" style="margin-bottom:10px">
          配置待应用：{curNode?.remote_apply?.pending_reason || "期望模式已保存，但远端尚未应用生效。"}
        </div>
      )}
      {curIsp?.server && (
        <div class="card-subtle small mono" style="margin-bottom:10px">
          当前已挂载：{(curIsp.type || "socks").toUpperCase()} · {curIsp.server}
          {curIsp.server_port ? `:${curIsp.server_port}` : ""}
          {curIsp.username ? ` · ${curIsp.username}` : ""} · {curIsp.ai_only ? "仅 AI" : "全局"}{pendingApply ? "（待应用）" : ""}
        </div>
      )}
      <label class="billing-toggle-row" for="isp-ai-only-toggle" style="margin-bottom:6px">
        <input
          id="isp-ai-only-toggle"
          type="checkbox"
          checked={aiOnly}
          onChange={(e) => setAiOnly((e.target as HTMLInputElement).checked)}
        />
        <span>仅 AI 域名走家宽（推荐：日常流量直连 VPS，避免跨洲绕行与 429）</span>
      </label>
      <div class="small muted" style="margin-bottom:10px">仅对带域名或 TLS SNI 的 AI 流量生效；纯 IP 直连默认走 VPS 直出。</div>
      <div class="field">
        <label for="isp-raw-input">粘贴代理字符串（支持 host:port:user:pass / socks5:// / curl）</label>
        <textarea id="isp-raw-input" rows={3} value={raw} placeholder="socks5://user:pass@198.51.100.10:1080" onInput={(e) => setRaw(e.currentTarget.value)} />
      </div>
      {parsed && <div class="card-subtle small mono">协议: {parsed.type} · 地址: {parsed.server}:{parsed.server_port}{parsed.username ? ` · 用户: ${parsed.username}` : ""} · 分流: {aiOnly ? "仅 AI" : "全局"}</div>}
      {isRemote && (
        <details class="card-subtle" style="margin-top:10px" open={pendingApply}>
          <summary class="small" style="cursor:pointer;font-weight:500">可选：提供一次性 SSH 凭据立即远程应用（仅驻留内存，不落盘）</summary>
          <div class="field-row" style="margin-top:8px">
            <div class="field">
              <label for="isp-ssh-user">SSH 用户</label>
              <input id="isp-ssh-user" type="text" value={sshUser} placeholder="root / ubuntu" onInput={(e) => setSshUser(e.currentTarget.value)} />
            </div>
            <div class="field">
              <label for="isp-ssh-port">SSH 端口</label>
              <input id="isp-ssh-port" type="number" min={1} max={65535} value={sshPort} placeholder="22" onInput={(e) => setSshPort(e.currentTarget.value)} />
            </div>
          </div>
          <div class="field">
            <label for="isp-ssh-pass">SSH 密码</label>
            <input id="isp-ssh-pass" type="password" value={sshPass} autoComplete="off" onInput={(e) => setSshPass(e.currentTarget.value)} />
          </div>
          <div class="field">
            <label for="isp-ssh-key">或 SSH 私钥</label>
            <textarea id="isp-ssh-key" rows={2} value={sshKey} autoComplete="off" placeholder="-----BEGIN ... PRIVATE KEY-----" onInput={(e) => setSshKey(e.currentTarget.value)} />
          </div>
        </details>
      )}
      {hostKeyPrompt && (
        <div class="card-subtle small text-warn" role="alert" style="margin-top:10px">
          <div><strong>{hostKeyPrompt.message}</strong></div>
          <div class="mono" style="margin-top:4px;overflow-wrap:anywhere">{hostKeyPrompt.keyType}: {hostKeyPrompt.fingerprint}</div>
          <div class="dialog-actions" style="margin-top:8px">
            <button class="btn tiny" type="button" onClick={() => setHostKeyPrompt(null)}>取消</button>
            <button class="btn tiny primary" type="button" disabled={busy} onClick={() => hostKeyPrompt.retry(hostKeyPrompt.fingerprint)}>确认指纹并应用</button>
          </div>
        </div>
      )}
      <div class="dialog-actions">
        <button class="btn tiny danger" type="button" disabled={busy} onClick={clearIsp}>清除家宽</button>
        {curIsp?.server && !raw.trim() && (
          <button class="btn tiny primary" type="button" disabled={busy || !canApplySplit} onClick={() => saveSplitMode()}>
            {pendingApply ? "应用分流模式" : "保存分流模式"}
          </button>
        )}
        <button class="btn tiny" type="button" onClick={onClose}>取消</button>
        <button class="btn tiny primary" type="submit" disabled={busy || !parsed}>挂载保存</button>
      </div>
    </form>
  );
}

function NetworkDiagBody({ nodeName, onClose }: { nodeName: string; onClose: () => void }) {
  const [res, setRes] = useState<NetworkDiagResult | null>(null);
  const [errMsg, setErrMsg] = useState("");
  const [running, setRunning] = useState(true);
  const { busy, run } = useAsyncAction();
  const abortRef = useRef<AbortController | null>(null);
  const retryTimerRef = useRef<number | null>(null);
  const aliveRef = useRef(true);

  const clearRetryTimer = () => {
    if (retryTimerRef.current != null) {
      window.clearTimeout(retryTimerRef.current);
      retryTimerRef.current = null;
    }
  };

  const runDiag = async (allowAutoRetry = true) => {
    clearRetryTimer();
    abortRef.current?.abort();
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    setRunning(true);
    setErrMsg("");
    try {
      const data = await dashboardApi.postNodeDiagnose(nodeName, 4, ctrl.signal);
      if (!aliveRef.current || ctrl.signal.aborted) return;
      setRes(data);
    } catch (err) {
      if (!aliveRef.current || ctrl.signal.aborted) return;
      const status = (err as { status?: number })?.status;
      const retryMs = Number((err as { data?: { retry_after_ms?: number } })?.data?.retry_after_ms || 0);
      if (allowAutoRetry && status === 429 && retryMs > 0) {
        setErrMsg(`正在等待诊断冷却（${Math.ceil(retryMs / 1000)}s 后自动复测）...`);
        retryTimerRef.current = window.setTimeout(() => {
          if (aliveRef.current) void runDiag(false);
        }, Math.min(retryMs + 50, 10000));
        return;
      }
      setErrMsg(`诊断失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      if (aliveRef.current && !ctrl.signal.aborted) setRunning(false);
    }
  };

  useEffect(() => {
    aliveRef.current = true;
    void runDiag();
    return () => {
      aliveRef.current = false;
      clearRetryTimer();
      abortRef.current?.abort();
    };
  }, [nodeName]);

  const switchAIOnly = () => void run(async () => {
    const before = nodes.value.find((n) => n.name === nodeName);
    const prevKey = `${before?.remote_apply?.config_sha256 || ""}|${before?.remote_apply?.applied_at || ""}`;
    try {
      const r = await dashboardApi.postEditNode({ name: nodeName, isp_ai_only: true, retry_apply: Boolean(res?.pending_apply) });
      notify(syncApplied(r.config_sync) || r.config_sync === "unchanged" ? `已将 ${nodeName} 切为仅 AI 走家宽` : "已保存仅 AI 分流，远端仍需应用生效");
      await refreshBootstrap(true);
      if (aliveRef.current) void runDiag(true);
    } catch (err) {
      const confirmed = isNetworkFailure(err) && await waitForConfirmed((snap) => {
        const cur = snap?.nodes?.find((n) => n.name === nodeName);
        if (!cur?.isp?.ai_only) return false;
        if (cur.local) return true;
        if (cur.remote_apply?.pending_apply) return false;
        const curKey = `${cur.remote_apply?.config_sha256 || ""}|${cur.remote_apply?.applied_at || ""}`;
        return Boolean(cur.remote_apply?.applied_at) && curKey !== prevKey;
      });
      if (confirmed) {
        notify(`已将 ${nodeName} 切为仅 AI 走家宽（连接重建后已确认）`);
        if (aliveRef.current) void runDiag(true);
        return;
      }
      notify(`切换失败：${err instanceof Error ? err.message : String(err)}`);
    }
  });

  const sevTag = res?.verdict.severity === "ok" ? "ok" : res?.verdict.severity === "bad" ? "bad" : "warn";
  const tcpAttempted = res?.node_tcp.attempted ?? res?.node_tcp.samples ?? 0;
  const tcpSucceeded = res?.node_tcp.succeeded ?? (res?.node_tcp.ok ? res.node_tcp.samples : 0);
  const fmtWarm = (leg: { warm_ok?: boolean; warm_rtt_ms: number; reused_conn?: boolean }) =>
    leg.warm_ok ? `复用连接 TTFB ${leg.warm_rtt_ms} ms${leg.reused_conn ? "" : " (未复用)"}` : "复用连接 TTFB 未测得";

  return (
    <div id="network-diag-panel">
      {running ? (
        <div class="card-subtle small muted">正在执行链路诊断（TCP / 直连出口 / 家宽出口）...</div>
      ) : errMsg ? (
        <div class="card-subtle small text-bad" role="status">{errMsg}</div>
      ) : res ? (
        <>
          {res.remote_node && (
            <div class="card-subtle small text-warn" role="status" style="margin-bottom:8px">
              远端节点提示：当前直连/家宽/内核探测均由主控机发起，不包含远端 VPS 自身出口、内核或客户端链路。
            </div>
          )}
          {res.pending_apply && (
            <div class="card-subtle small text-warn" role="status" style="margin-bottom:8px">
              配置待应用：期望分流模式已保存，但远端配置尚未确认生效。
            </div>
          )}
          <div class="card-subtle" style="margin-bottom:10px">
            <div class="banner-row">
              <strong>{res.verdict.summary}</strong>
              <span class={`tag ${sevTag}`}>{res.verdict.code}</span>
            </div>
            {res.scope_note && <div class="small muted" style="margin-top:4px">{res.scope_note}</div>}
            {res.verdict.warnings?.map((w, i) => (
              <div key={i} class="small text-bad" style="margin-top:4px">{w}</div>
            ))}
            {res.verdict.recommendations?.map((r, i) => (
              <div key={i} class="small muted" style="margin-top:4px">建议：{r}</div>
            ))}
          </div>
          <div class="card-subtle small mono" style="margin-bottom:8px">
            <div>
              <strong>节点 TCP</strong> ({res.node_tcp.host}:{res.node_tcp.port} · 成功 {tcpSucceeded}/{tcpAttempted}): {res.node_tcp.ok ? `${res.node_tcp.avg_ms} ms (min ${res.node_tcp.min_ms} / max ${res.node_tcp.max_ms})` : res.node_tcp.error || "失败"}
              {res.node_tcp.protocol_note === "tcp_only_udp_quic_not_probed" ? " · 未测 UDP/QUIC" : ""}
            </div>
            <div style="margin-top:4px">
              <strong>直连出口</strong> (执行机: {res.direct_egress.vantage || res.probe_vantage}): {res.direct_egress.ok ? `${res.direct_egress.colo || "-"} · ${fmtWarm(res.direct_egress)} · 冷 TTFB ${res.direct_egress.cold_ttfb_ms} ms · 首字节后均速 ${res.direct_egress.steady_mbps} Mbps` : res.direct_egress.timed_out ? "探测超时" : res.direct_egress.error || "失败"}
            </div>
            {res.has_isp && res.isp_egress && (
              <div style="margin-top:4px">
                <strong>家宽出口</strong> (执行机: {res.isp_egress.vantage || res.probe_vantage} · {res.isp_ai_only ? "仅 AI" : "全局"}{res.pending_apply ? " · 待应用" : ""}): {res.isp_egress.rate_limited ? "HTTP 429 限流" : res.isp_egress.ok ? `${res.isp_egress.colo || "-"} · ${fmtWarm(res.isp_egress)} · 冷 TTFB ${res.isp_egress.cold_ttfb_ms} ms · 首字节后均速 ${res.isp_egress.steady_mbps} Mbps` : res.isp_egress.timed_out ? "探测超时" : res.isp_egress.error || "失败"}
              </div>
            )}
            {res.kernel_tuning?.congestion_control && (
              <div style="margin-top:4px">
                <strong>内核默认</strong> (执行机: {res.kernel_tuning.host_scope || res.probe_vantage} · 系统默认值): {res.kernel_tuning.congestion_control} / {res.kernel_tuning.qdisc || "-"}
              </div>
            )}
          </div>
        </>
      ) : null}
      <div class="dialog-actions">
        <button class="btn tiny" type="button" disabled={running || busy} onClick={() => void runDiag()}>重新测速</button>
        {res?.has_isp && (!res.isp_ai_only || res.pending_apply) && (
          <button class="btn tiny primary" type="button" disabled={running || busy} onClick={switchAIOnly}>
            {res.isp_ai_only && res.pending_apply ? "重试应用仅 AI 分流" : "一键切为仅 AI 分流"}
          </button>
        )}
        <button class="btn tiny" type="button" onClick={onClose}>关闭</button>
      </div>
    </div>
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
          <div><strong>系统版本</strong> <span class="version-tag mono num" id="current-version-tag">{settings.value.version || "v1.5.10"}</span></div>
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

const CURRENCY_OPTIONS = ["USD", "CNY", "EUR", "HKD", "JPY", "GBP"];

function formatBillingMoney(currency: string | undefined, amount: number): string {
  const cur = (currency || "USD").toUpperCase();
  const sign = amount < 0 ? "-" : "";
  const abs = Math.abs(amount).toFixed(2);
  if (cur === "USD") return `${sign}$${abs}`;
  if (cur === "CNY" || cur === "RMB") return `${sign}¥${abs}`;
  if (cur === "EUR") return `${sign}€${abs}`;
  return `${sign}${cur} ${abs}`;
}

function parseOptionalNumber(raw: string): number | undefined {
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const num = Number(trimmed);
  return Number.isFinite(num) ? num : Number.NaN;
}

type BillingEntryLike = ReturnType<typeof findBillingHost>;

// Before a custom rule exists, mirror the provider package (e.g. a 512 GB cloud quota)
// in the form so the defaults never contradict the status strip above it.
export function inferFormMode(entry: BillingEntryLike): BillingMode {
  if (entry?.rule_configured) return entry.rule?.mode || "unlimited";
  if (entry?.status?.mode === "package" && Number(entry.status.limit_gb ?? 0) > 0) return "package";
  return entry?.rule?.mode || "unlimited";
}

export function inferFormLimit(entry: BillingEntryLike): string {
  if (entry?.rule?.package_limit_gb) return String(entry.rule.package_limit_gb);
  if (!entry?.rule_configured && Number(entry?.status?.limit_gb ?? 0) > 0) return String(Number(entry!.status.limit_gb));
  return "";
}

function BillingBody({ host, nodeName, onClose }: { host: string; nodeName?: string; onClose: () => void }) {
  void billing.value;
  const entry = findBillingHost(host);
  const currentRule = entry?.rule;
  const currentMode: BillingMode = currentRule?.mode || "unlimited";
  const meterKind =
    entry?.meter_kind ||
    (entry?.data_source === "cloud_api" && !entry.rule_configured
      ? "provider_meter"
      : entry?.rule_configured || entry?.agent_registered || entry?.data_source === "agent" || entry?.data_source === "local_nic"
        ? "nic_meter"
        : "unmetered");
  const isProviderMeter = meterKind === "provider_meter";

  const [tab, setTab] = useState<"rule" | "actions">("rule");
  const [mode, setMode] = useState<BillingMode>(inferFormMode(entry));
  const [direction, setDirection] = useState<BillingDirection>(currentRule?.direction || "tx_only");
  const [currency, setCurrency] = useState((currentRule?.currency || "USD").toUpperCase());
  const [cycleMode, setCycleMode] = useState<BillingCycleMode>(currentRule?.cycle?.mode || "monthly");
  const [resetDay, setResetDay] = useState(String(currentRule?.cycle?.reset_day || 1));
  const [intervalDays, setIntervalDays] = useState(String(currentRule?.cycle?.interval_days || 30));
  const [anchorDate, setAnchorDate] = useState(
    currentRule?.cycle?.anchor_at ? String(currentRule.cycle.anchor_at).slice(0, 10) : new Date().toISOString().slice(0, 10),
  );
  const [packageLimitGB, setPackageLimitGB] = useState(inferFormLimit(entry));
  const [monthlyFee, setMonthlyFee] = useState(
    currentRule?.monthly_fee ? String(currentRule.monthly_fee) : "",
  );
  const [warnPct, setWarnPct] = useState(String(currentRule?.warn_pct || 75));
  const [tripPct, setTripPct] = useState(String(currentRule?.trip_pct || 85));
  const [balanceAmount, setBalanceAmount] = useState(
    currentRule?.balance_anchor?.amount != null ? String(currentRule.balance_anchor.amount) : "",
  );
  const [unitPrice, setUnitPrice] = useState(
    currentRule?.unit_price_per_gb ? String(currentRule.unit_price_per_gb) : "",
  );
  const [freeTierGB, setFreeTierGB] = useState(
    currentRule?.free_tier_gb ? String(currentRule.free_tier_gb) : "",
  );
  const [minBalanceStop, setMinBalanceStop] = useState(
    currentRule?.min_balance_stop != null ? String(currentRule.min_balance_stop) : "1",
  );
  const [monthlyBudgetCap, setMonthlyBudgetCap] = useState(
    currentRule?.monthly_budget_cap ? String(currentRule.monthly_budget_cap) : "",
  );
  const [autoPause, setAutoPause] = useState(currentRule?.auto_pause ?? true);

  const [topupAmount, setTopupAmount] = useState("");
  const [topupNote, setTopupNote] = useState("");
  const [calTotalGB, setCalTotalGB] = useState("");
  const [calRxGB, setCalRxGB] = useState("");
  const [calTxGB, setCalTxGB] = useState("");
  const [calBalance, setCalBalance] = useState("");
  const [calNote, setCalNote] = useState("");

  const [errMsg, setErrMsg] = useState("");
  const [invalidField, setInvalidField] = useState("");
  const dirtyRef = useRef(false);
  const syncedSigRef = useRef(entry ? `${host}:${entry.rule.updated_at || ""}` : "");
  const { busy, run } = useAsyncAction();

  const failField = (fieldId: string, msg: string) => {
    setInvalidField(fieldId);
    setErrMsg(msg);
    const el = typeof document !== "undefined" ? document.getElementById(fieldId) : null;
    el?.focus();
  };

  useEffect(() => {
    if (!entry) {
      void refreshBilling();
      return;
    }
    const sig = `${host}:${entry.rule.updated_at || ""}`;
    if (!dirtyRef.current && syncedSigRef.current !== sig) {
      syncedSigRef.current = sig;
      const r = entry.rule;
      setMode(inferFormMode(entry));
      setDirection(r.direction || "tx_only");
      setCurrency((r.currency || "USD").toUpperCase());
      setCycleMode(r.cycle?.mode || "monthly");
      setResetDay(String(r.cycle?.reset_day || 1));
      setIntervalDays(String(r.cycle?.interval_days || 30));
      setAnchorDate(r.cycle?.anchor_at ? String(r.cycle.anchor_at).slice(0, 10) : new Date().toISOString().slice(0, 10));
      setPackageLimitGB(inferFormLimit(entry));
      setMonthlyFee(r.monthly_fee ? String(r.monthly_fee) : "");
      setWarnPct(String(r.warn_pct || 75));
      setTripPct(String(r.trip_pct || 85));
      setBalanceAmount(r.balance_anchor?.amount != null ? String(r.balance_anchor.amount) : "");
      setUnitPrice(r.unit_price_per_gb ? String(r.unit_price_per_gb) : "");
      setFreeTierGB(r.free_tier_gb ? String(r.free_tier_gb) : "");
      setMinBalanceStop(r.min_balance_stop != null ? String(r.min_balance_stop) : "1");
      setMonthlyBudgetCap(r.monthly_budget_cap ? String(r.monthly_budget_cap) : "");
      setAutoPause(r.auto_pause ?? true);
    }
  }, [entry, host]);

  const markDirty = () => {
    dirtyRef.current = true;
    setErrMsg("");
    setInvalidField("");
  };

  const refreshAll = async () => {
    await Promise.all([refreshBilling(), refreshBootstrap()]);
  };

  const currencyList = CURRENCY_OPTIONS.includes(currency) ? CURRENCY_OPTIONS : [currency, ...CURRENCY_OPTIONS];
  const st = entry?.status;
  const isPaused = Boolean(entry?.manual_paused || entry?.quota_paused || st?.state === "tripped");

  const saveRule = (e: Event) => {
    e.preventDefault();
    setErrMsg("");
    setInvalidField("");
    const parsedResetDay = Number(resetDay);
    const parsedIntervalDays = Number(intervalDays);
    if (cycleMode === "monthly" && (!Number.isInteger(parsedResetDay) || parsedResetDay < 1 || parsedResetDay > 31)) {
      return failField("billing-reset-day", "重置日需为 1 至 31 的整数");
    }
    if (cycleMode === "fixed_days") {
      if (!Number.isInteger(parsedIntervalDays) || parsedIntervalDays < 1) {
        return failField("billing-interval-days", "周期天数需为大于 0 的整数");
      }
      if (!/^\d{4}-\d{2}-\d{2}$/.test(anchorDate)) {
        return failField("billing-anchor-date", "请选择有效的账期起始日期");
      }
    }

    const rulePayload: Partial<HostBillingRule> = {
      mode,
      direction,
      currency: currency.trim().toUpperCase() || "USD",
      cycle: {
        mode: cycleMode,
        reset_day: cycleMode === "monthly" ? parsedResetDay : (currentRule?.cycle?.reset_day || 1),
        ...(cycleMode === "fixed_days"
          ? { interval_days: parsedIntervalDays, anchor_at: `${anchorDate}T00:00:00Z` }
          : {}),
      },
      auto_pause: autoPause,
    };

    if (mode === "package") {
      const limit = Number(packageLimitGB);
      const fee = monthlyFee.trim() ? Number(monthlyFee) : 0;
      const warn = Number(warnPct);
      const trip = Number(tripPct);
      if (!Number.isFinite(limit) || limit <= 0) return failField("billing-limit-gb", "请填写大于 0 的月包上限 (GB)");
      if (!Number.isFinite(fee) || fee < 0) return failField("billing-monthly-fee", "固定月费不能为负数");
      if (!Number.isFinite(warn) || !Number.isFinite(trip) || warn < 0 || trip > 100 || warn > trip) {
        return failField("billing-warn-pct", "预警与熔断阈值需在 0–100 之间且预警不高于熔断");
      }
      rulePayload.package_limit_gb = limit;
      rulePayload.monthly_fee = fee;
      rulePayload.warn_pct = warn;
      rulePayload.trip_pct = trip;
    } else if (mode === "prepaid") {
      const price = Number(unitPrice);
      const bal = balanceAmount.trim() ? Number(balanceAmount) : 0;
      const free = freeTierGB.trim() ? Number(freeTierGB) : 0;
      const minStop = minBalanceStop.trim() ? Number(minBalanceStop) : 0;
      const cap = monthlyBudgetCap.trim() ? Number(monthlyBudgetCap) : 0;
      if (!Number.isFinite(price) || price <= 0) return failField("billing-unit-price", "请填写大于 0 的流量单价");
      if (!Number.isFinite(bal) || !Number.isFinite(minStop)) return failField("billing-balance", "余额字段需为有效数字");
      if (!Number.isFinite(free) || free < 0 || !Number.isFinite(cap) || cap < 0) {
        return failField(free < 0 || !Number.isFinite(free) ? "billing-free-tier" : "billing-budget-cap", "免费额度与预算封顶不能为负数");
      }
      rulePayload.unit_price_per_gb = price;
      rulePayload.free_tier_gb = free;
      rulePayload.min_balance_stop = minStop;
      rulePayload.monthly_budget_cap = cap;
      rulePayload.balance_anchor = {
        amount: bal,
        cost_at_anchor: currentRule?.balance_anchor?.cost_at_anchor ?? 0,
      };
    } else {
      const fee = monthlyFee.trim() ? Number(monthlyFee) : 0;
      if (!Number.isFinite(fee) || fee < 0) return failField("billing-unlimited-fee", "固定月费不能为负数");
      rulePayload.monthly_fee = fee;
    }

    void run(async () => {
      try {
        await dashboardApi.postBillingRule({ host, rule: rulePayload });
        notify(`已保存 ${nodeName || host} 计费规则`);
        await refreshAll();
        onClose();
      } catch (err) {
        setErrMsg(`保存失败：${err instanceof Error ? err.message : String(err)}`);
      }
    });
  };

  const submitTopup = (e: Event) => {
    e.preventDefault();
    setErrMsg("");
    setInvalidField("");
    const amt = Number(topupAmount);
    if (!Number.isFinite(amt) || amt <= 0) return failField("billing-topup-amount", "充值金额需大于 0");
    void run(async () => {
      try {
        await dashboardApi.postBillingTopup({ host, amount: amt, note: topupNote.trim() });
        setTopupAmount("");
        setTopupNote("");
        notify(`已记录充值 ${formatBillingMoney(currentRule?.currency || currency, amt)}`);
        await refreshAll();
      } catch (err) {
        setErrMsg(`充值失败：${err instanceof Error ? err.message : String(err)}`);
      }
    });
  };

  const submitCalibrate = (e: Event) => {
    e.preventDefault();
    setErrMsg("");
    setInvalidField("");
    const rx = parseOptionalNumber(calRxGB);
    const tx = parseOptionalNumber(calTxGB);
    const tot = parseOptionalNumber(calTotalGB);
    const bal = currentMode === "prepaid" ? parseOptionalNumber(calBalance) : undefined;
    if (rx === undefined && tx === undefined && tot === undefined && bal === undefined) {
      return failField("billing-cal-total", "请至少填写一项校准值");
    }
    if ((rx !== undefined && (!Number.isFinite(rx) || rx < 0)) ||
        (tx !== undefined && (!Number.isFinite(tx) || tx < 0)) ||
        (tot !== undefined && (!Number.isFinite(tot) || tot < 0)) ||
        (bal !== undefined && !Number.isFinite(bal))) {
      return failField("billing-cal-total", "校准值需为有效数字且流量不能为负数");
    }
    const payload: {
      host: string;
      target_rx_gb?: number;
      target_tx_gb?: number;
      target_total_gb?: number;
      actual_balance?: number;
      note?: string;
    } = { host };
    if (tot !== undefined) payload.target_total_gb = tot;
    if (rx !== undefined) payload.target_rx_gb = rx;
    if (tx !== undefined) payload.target_tx_gb = tx;
    if (bal !== undefined) payload.actual_balance = bal;
    if (calNote.trim()) payload.note = calNote.trim();

    void run(async () => {
      try {
        await dashboardApi.postBillingCalibrate(payload);
        setCalTotalGB("");
        setCalRxGB("");
        setCalTxGB("");
        setCalBalance("");
        setCalNote("");
        notify("账单校准已生效");
        await refreshAll();
      } catch (err) {
        setErrMsg(`校准失败：${err instanceof Error ? err.message : String(err)}`);
      }
    });
  };

  const togglePause = (paused: boolean) => {
    setErrMsg("");
    void run(async () => {
      try {
        await dashboardApi.postBillingResume({ host, paused });
        notify(paused ? `已暂停 ${nodeName || host} 代理服务` : `已恢复 ${nodeName || host} 代理服务`);
        await refreshAll();
      } catch (err) {
        setErrMsg(`操作失败：${err instanceof Error ? err.message : String(err)}`);
      }
    });
  };

  const recentTopups = currentRule?.topups ? [...currentRule.topups].slice(-5).reverse() : [];

  const meterOnline = entry?.meter_online ?? entry?.agent_online ?? false;

  return (
    <>
      {entry && st && (
        <div class="card-subtle billing-status-strip small mono num">
          {meterKind === "provider_meter" ? (
            <span>{meterOnline ? "云商计量" : "云商待刷新"} · 官方口径 {Number(st.billed_gb ?? 0).toFixed(1)} GB（无分向）</span>
          ) : meterKind === "unmetered" ? (
            <span>未开启流量统计（不影响代理连通）</span>
          ) : (
            <span>{meterOnline ? "计量在线" : "计量离线"} · 入 {Number(st.effective_rx_gb ?? 0).toFixed(1)} / 出 {Number(st.effective_tx_gb ?? 0).toFixed(1)} GB · 计费 {Number(st.billed_gb ?? 0).toFixed(1)} GB</span>
          )}
          {st.mode === "prepaid" ? (
            <span>余额 {formatBillingMoney(st.currency, Number(st.remaining_balance ?? 0))} · 本期 {formatBillingMoney(st.currency, Number(st.cycle_cost ?? 0))}</span>
          ) : st.mode === "package" && Number(st.limit_gb ?? 0) > 0 ? (
            <span>限额 {Number(st.limit_gb).toFixed(0)} GB ({Number(st.percent ?? 0).toFixed(1)}%)</span>
          ) : null}
        </div>
      )}

      <div class="tabs" role="tablist" aria-label="计费设置标签">
        <button
          class={`tab-btn${tab === "rule" ? " active" : ""}`}
          type="button"
          role="tab"
          aria-selected={tab === "rule"}
          onClick={() => { setTab("rule"); setErrMsg(""); }}
        >
          计费规则
        </button>
        <button
          class={`tab-btn${tab === "actions" ? " active" : ""}`}
          type="button"
          role="tab"
          aria-selected={tab === "actions"}
          onClick={() => { setTab("actions"); setErrMsg(""); }}
        >
          账务操作
        </button>
      </div>

      {errMsg && <div class="small text-bad" id="billing-err" role="status">{errMsg}</div>}

      {tab === "rule" ? (
        <form id="billing-rule-form" noValidate onSubmit={saveRule}>
          {entry && !entry.rule_configured && meterKind === "provider_meter" && Number(st?.billed_gb ?? 0) > 0 && (
            <div class="card-subtle small muted" style="margin-bottom:10px">
              保存自定义规则时，系统将自动以当前云商读数（{Number(st!.billed_gb).toFixed(1)} GB）作为初始校准锚点，不会清零已用流量。
            </div>
          )}
          <div class="field-row">
            <div class="field">
              <label for="billing-mode">计费模式</label>
              <select id="billing-mode" value={mode} onChange={(e) => {
                markDirty();
                const nextMode = (e.target as HTMLSelectElement).value as BillingMode;
                if (mode === "unlimited" && nextMode !== "unlimited") {
                  setAutoPause(true);
                }
                setMode(nextMode);
              }}>
                <option value="package">固定月包</option>
                <option value="prepaid">充值余额按量</option>
                <option value="unlimited">不限流量</option>
              </select>
            </div>
            <div class="field">
              <label for="billing-currency">币种</label>
              <select id="billing-currency" value={currency} onChange={(e) => { markDirty(); setCurrency((e.target as HTMLSelectElement).value); }}>
                {currencyList.map((cur) => <option key={cur} value={cur}>{cur}</option>)}
              </select>
            </div>
          </div>

          <div class="field-row">
            {!isProviderMeter && (
              <div class="field">
                <label for="billing-direction">计费方向</label>
                <select id="billing-direction" value={direction} onChange={(e) => { markDirty(); setDirection((e.target as HTMLSelectElement).value as BillingDirection); }}>
                  <option value="tx_only">仅出站</option>
                  <option value="rx_only">仅入站</option>
                  <option value="rx_plus_tx">双向相加</option>
                  <option value="max_rx_tx">取大值</option>
                  <option value="min_rx_tx">取小值</option>
                </select>
              </div>
            )}
            <div class="field">
              <label for="billing-cycle-mode">账期方式</label>
              <select id="billing-cycle-mode" value={cycleMode} onChange={(e) => { markDirty(); setCycleMode((e.target as HTMLSelectElement).value as BillingCycleMode); }}>
                <option value="monthly">按月固定日</option>
                <option value="fixed_days">每 N 天</option>
                <option value="manual">手动重置</option>
              </select>
            </div>
            {cycleMode === "monthly" && (
              <div class="field">
                <label for="billing-reset-day">每月重置日</label>
                <input id="billing-reset-day" type="number" min={1} max={31} value={resetDay} onInput={(e) => { markDirty(); setResetDay((e.target as HTMLInputElement).value); }} />
              </div>
            )}
            {cycleMode === "fixed_days" && (
              <>
                <div class="field">
                  <label for="billing-interval-days">周期天数</label>
                  <input id="billing-interval-days" type="number" min={1} value={intervalDays} onInput={(e) => { markDirty(); setIntervalDays((e.target as HTMLInputElement).value); }} />
                </div>
                <div class="field">
                  <label for="billing-anchor-date">起始日期</label>
                  <input id="billing-anchor-date" type="date" value={anchorDate} onInput={(e) => { markDirty(); setAnchorDate((e.target as HTMLInputElement).value); }} />
                </div>
              </>
            )}
          </div>

          {mode === "package" && (
            <div class="field-row">
              <div class="field">
                <label for="billing-limit-gb">月包上限 (GB)</label>
                <input id="billing-limit-gb" type="number" step="any" min={0} placeholder="500" aria-invalid={invalidField === "billing-limit-gb" || undefined} aria-describedby={invalidField === "billing-limit-gb" ? "billing-err" : undefined} value={packageLimitGB} onInput={(e) => { markDirty(); setPackageLimitGB((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-monthly-fee">固定月费（选填）</label>
                <input id="billing-monthly-fee" type="number" step="any" min={0} placeholder="0" value={monthlyFee} onInput={(e) => { markDirty(); setMonthlyFee((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-warn-pct">预警阈值 (%)</label>
                <input id="billing-warn-pct" type="number" min={0} max={100} value={warnPct} onInput={(e) => { markDirty(); setWarnPct((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-trip-pct">熔断阈值 (%)</label>
                <input id="billing-trip-pct" type="number" min={0} max={100} value={tripPct} onInput={(e) => { markDirty(); setTripPct((e.target as HTMLInputElement).value); }} />
              </div>
            </div>
          )}

          {mode === "prepaid" && (
            <div class="field-row">
              <div class="field">
                <label for="billing-balance">当前余额锚点</label>
                <input id="billing-balance" type="number" step="any" placeholder="10" value={balanceAmount} onInput={(e) => { markDirty(); setBalanceAmount((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-unit-price">超出单价 (/GB)</label>
                <input id="billing-unit-price" type="number" step="any" min={0} placeholder="0.12" aria-invalid={invalidField === "billing-unit-price" || undefined} aria-describedby={invalidField === "billing-unit-price" ? "billing-err" : undefined} value={unitPrice} onInput={(e) => { markDirty(); setUnitPrice((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-free-tier">免费额度 (GB)</label>
                <input id="billing-free-tier" type="number" step="any" min={0} placeholder="1" value={freeTierGB} onInput={(e) => { markDirty(); setFreeTierGB((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-min-balance">保底停机余额</label>
                <input id="billing-min-balance" type="number" step="any" placeholder="1" value={minBalanceStop} onInput={(e) => { markDirty(); setMinBalanceStop((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-budget-cap">月花销封顶（0 不限）</label>
                <input id="billing-budget-cap" type="number" step="any" min={0} placeholder="0" value={monthlyBudgetCap} onInput={(e) => { markDirty(); setMonthlyBudgetCap((e.target as HTMLInputElement).value); }} />
              </div>
            </div>
          )}

          {mode === "unlimited" && (
            <div class="field">
              <label for="billing-unlimited-fee">固定月费（选填）</label>
              <input id="billing-unlimited-fee" type="number" step="any" min={0} placeholder="0" value={monthlyFee} onInput={(e) => { markDirty(); setMonthlyFee((e.target as HTMLInputElement).value); }} />
            </div>
          )}

          {mode !== "unlimited" && (
            <label class="billing-toggle-row" for="billing-auto-pause">
              <input
                id="billing-auto-pause"
                type="checkbox"
                checked={autoPause}
                onChange={(e) => { markDirty(); setAutoPause((e.target as HTMLInputElement).checked); }}
              />
              <span>超限自动熔断停服 sing-box（保留 SSH）</span>
            </label>
          )}

          <div class="dialog-actions">
            <button class="btn tiny" type="button" onClick={onClose}>取消</button>
            <button class="btn tiny primary" type="submit" disabled={busy}>{busy ? "保存中..." : "保存规则"}</button>
          </div>
        </form>
      ) : (
        <div class="billing-actions-panel">
          {currentMode === "prepaid" && (
            <form class="card-subtle billing-section" id="billing-topup-form" noValidate onSubmit={submitTopup}>
              <div class="subhead">记录充值</div>
              <div class="field-row">
                <div class="field" style="margin-bottom:0">
                  <label for="billing-topup-amount">充值金额 ({currentRule?.currency || currency})</label>
                  <input id="billing-topup-amount" type="number" step="any" min={0} placeholder="10" aria-invalid={invalidField === "billing-topup-amount" || undefined} aria-describedby={invalidField === "billing-topup-amount" ? "billing-err" : undefined} value={topupAmount} onInput={(e) => { setInvalidField(""); setErrMsg(""); setTopupAmount((e.target as HTMLInputElement).value); }} />
                </div>
                <div class="field" style="margin-bottom:0">
                  <label for="billing-topup-note">备注（选填）</label>
                  <input id="billing-topup-note" type="text" placeholder="如：续费充值" value={topupNote} onInput={(e) => setTopupNote((e.target as HTMLInputElement).value)} />
                </div>
              </div>
              <div class="dialog-actions">
                <button class="btn tiny primary" type="submit" disabled={busy}>记录充值</button>
              </div>
              {recentTopups.length > 0 && (
                <details class="small muted">
                  <summary style="cursor:pointer">最近 {recentTopups.length} 笔充值记录</summary>
                  <ul class="billing-topup-list mono num">
                    {recentTopups.map((t, i) => (
                      <li key={`${t.at}-${i}`}>
                        <span>{t.at.slice(0, 10)}</span>
                        <span>+{formatBillingMoney(currentRule?.currency || currency, t.amount)}</span>
                        {t.note && <span class="muted">{t.note}</span>}
                      </li>
                    ))}
                  </ul>
                </details>
              )}
            </form>
          )}

          <form class="card-subtle billing-section" id="billing-calibrate-form" noValidate onSubmit={submitCalibrate}>
            <div class="subhead">校准账单</div>
            <p class="small muted" style="margin:0">仅调整校准偏移量，不改动内核原始计数；选填需要校准的字段。</p>
            <div class="field-row">
              <div class="field" style="margin-bottom:0">
                <label for="billing-cal-total">目标总计费 (GB)</label>
                <input id="billing-cal-total" type="number" step="any" min={0} aria-invalid={invalidField === "billing-cal-total" || undefined} aria-describedby={invalidField === "billing-cal-total" ? "billing-err" : undefined} value={calTotalGB} onInput={(e) => { setInvalidField(""); setErrMsg(""); setCalTotalGB((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field" style="margin-bottom:0">
                <label for="billing-cal-rx">目标入站 (GB)</label>
                <input id="billing-cal-rx" type="number" step="any" min={0} value={calRxGB} onInput={(e) => setCalRxGB((e.target as HTMLInputElement).value)} />
              </div>
              <div class="field" style="margin-bottom:0">
                <label for="billing-cal-tx">目标出站 (GB)</label>
                <input id="billing-cal-tx" type="number" step="any" min={0} value={calTxGB} onInput={(e) => setCalTxGB((e.target as HTMLInputElement).value)} />
              </div>
              {currentMode === "prepaid" && (
                <div class="field" style="margin-bottom:0">
                  <label for="billing-cal-balance">真实余额 ({currentRule?.currency || currency})</label>
                  <input id="billing-cal-balance" type="number" step="any" value={calBalance} onInput={(e) => setCalBalance((e.target as HTMLInputElement).value)} />
                </div>
              )}
            </div>
            <div class="field" style="margin-bottom:0">
              <label for="billing-cal-note">备注（选填）</label>
              <input id="billing-cal-note" type="text" placeholder="如：对照云控制台账单" value={calNote} onInput={(e) => setCalNote((e.target as HTMLInputElement).value)} />
            </div>
            <div class="dialog-actions">
              <button class="btn tiny primary" type="submit" disabled={busy}>校准账单</button>
            </div>
          </form>

          <div class="card-subtle billing-section">
            <div class="banner-row">
              <div>
                <div class="subhead">服务状态控制</div>
                <p class="small muted" style="margin:4px 0 0">
                  {entry?.manual_paused
                    ? "当前已手动暂停，节点下次心跳将停止 sing-box（保留 SSH）。"
                    : entry?.quota_paused || st?.state === "tripped"
                      ? "当前已触发熔断，恢复前请确认余额或额度充足。"
                      : "手动暂停仅停止代理服务，不影响 SSH 连接。"}
                </p>
              </div>
              {isPaused ? (
                <button class="btn tiny primary" type="button" disabled={busy} onClick={() => togglePause(false)}>
                  恢复服务
                </button>
              ) : (
                <button class="btn tiny danger" type="button" disabled={busy} onClick={() => togglePause(true)}>
                  暂停服务
                </button>
              )}
            </div>
          </div>

          <div class="dialog-actions">
            <button class="btn tiny" type="button" onClick={onClose}>完成</button>
          </div>
        </div>
      )}
    </>
  );
}

function AttachAgentBody({ host, nodeName, onClose }: { host: string; nodeName: string; onClose: () => void }) {
  const [command, setCommand] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [expiresIn, setExpiresIn] = useState(900);
  const [loadingCmd, setLoadingCmd] = useState(true);

  const issue = async () => {
    setLoadingCmd(true);
    setErrMsg("");
    try {
      const res = await dashboardApi.postAttachAgent({ host, name: nodeName });
      if (!res?.ok || !res.command) {
        setErrMsg(res?.error || "未能生成安装命令");
        return;
      }
      setCommand(res.command);
      if (typeof res.expires_in === "number" && res.expires_in > 0) setExpiresIn(res.expires_in);
    } catch (err) {
      setErrMsg(`生成失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setLoadingCmd(false);
    }
  };

  useEffect(() => {
    void issue();
  }, [host, nodeName]);

  const mins = Math.max(1, Math.round(expiresIn / 60));

  return (
    <>
      <p class="small muted" style="margin:0">
        仅安装轻量流量统计 agent，不重启 sing-box，不影响代理与 SSH 连接；令牌 {mins} 分钟有效且仅可使用一次。
      </p>
      {loadingCmd ? (
        <div class="card-subtle small muted">正在生成一次性接入命令...</div>
      ) : errMsg ? (
        <div class="card-subtle small text-bad" role="status">{errMsg}</div>
      ) : (
        <div class="copy-box" id="attach-agent-command" style="word-break:break-all">{command}</div>
      )}
      <div class="dialog-actions">
        <button class="btn tiny" type="button" disabled={loadingCmd} onClick={() => void issue()}>
          重新生成令牌
        </button>
        {command && (
          <button
            class="btn tiny"
            type="button"
            onClick={() => void copyText(command).then((ok) => notify(ok ? "安装命令已复制" : "请手动复制"))}
          >
            <Icon name="copy" size={13} />
            <span>复制安装命令</span>
          </button>
        )}
        <button
          class="btn tiny primary"
          type="button"
          onClick={() => {
            void (async () => {
              await Promise.all([refreshBootstrap(), refreshBilling()]);
              onClose();
            })();
          }}
        >
          已执行，刷新状态
        </button>
      </div>
    </>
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
  const closeInstance = (expected: typeof m) => {
    if (expected && activeModal.value === expected) activeModal.value = null;
  };
  const { busy, run } = useAsyncAction();

  return (
    <>
      <Sheet id="client-hub-dialog" title="连接本机客户端" icon="zap" open={m?.kind === "client-hub"} onClose={close}><ClientHubBody onClose={close} /></Sheet>
      <Sheet id="qr-dialog" title="订阅与二维码" icon="qr" open={m?.kind === "qr"} onClose={close}>
        {m?.kind === "qr" && <DevicePairing key={m.deviceId || "list"} initialId={m.deviceId} />}
        <LegacySubscription />
      </Sheet>
      <Sheet id="relay-dialog" title={m?.kind === "relay" ? `中转路由 · ${m.nodeName}` : "中转路由"} icon="globe" open={m?.kind === "relay"} onClose={close}>{m?.kind === "relay" && <RelayBody key={m.nodeName} nodeName={m.nodeName} onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="isp-dialog" title={m?.kind === "isp" ? `挂载家宽 · ${m.nodeName}` : "挂载家宽"} icon="home" open={m?.kind === "isp"} onClose={close}>{m?.kind === "isp" && <IspBody key={m.nodeName} nodeName={m.nodeName} onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="network-diag-dialog" title={m?.kind === "network-diag" ? `链路诊断 · ${m.nodeName}` : "链路诊断"} icon="gauge" open={m?.kind === "network-diag"} onClose={close}>{m?.kind === "network-diag" && <NetworkDiagBody key={m.nodeName} nodeName={m.nodeName} onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="billing-dialog" title={m?.kind === "billing" ? `计费设置 · ${m.nodeName || m.host}` : "计费设置"} icon="gauge" open={m?.kind === "billing"} onClose={close}>{m?.kind === "billing" && <BillingBody key={m.host} host={m.host} nodeName={m.nodeName} onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="attach-agent-dialog" title={m?.kind === "attach-agent" ? `开启流量统计 · ${m.nodeName}` : "开启流量统计"} icon="activity" open={m?.kind === "attach-agent"} onClose={close}>{m?.kind === "attach-agent" && <AttachAgentBody key={m.host} host={m.host} nodeName={m.nodeName} onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="settings-dialog" title="偏好设置与更新" icon="settings" open={m?.kind === "settings"} onClose={close}>{m?.kind === "settings" && <SettingsBody onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="account-dialog" title="账户与安全" icon="lock" open={m?.kind === "account"} onClose={close}>{m?.kind === "account" && <AccountBody onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="backup-dialog" title={m?.kind === "backup" && m.mode === "import" ? "解密恢复备份" : "备份加密口令"} icon="hard-drive" open={m?.kind === "backup"} onClose={close}>{m?.kind === "backup" && <BackupBody mode={m.mode} fileText={m.fileText} onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="feedback-dialog" title="反馈与诊断" icon="message-square" open={m?.kind === "feedback"} onClose={close}>{m?.kind === "feedback" && <FeedbackBody onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="confirm-dialog" title={m?.kind === "confirm" ? m.title : "确认操作"} icon="alert" open={m?.kind === "confirm"} onClose={close}>
        {m?.kind === "confirm" && (
          <>
            <p class="small muted" style="margin:0;overflow-wrap:anywhere;white-space:pre-line">{m.message}</p>
            <div class="dialog-actions">
              <button class="btn tiny" type="button" disabled={busy} onClick={() => closeInstance(m)}>取消</button>
              <button class={`btn tiny ${m.danger ? "danger" : "primary"}`} type="button" disabled={busy} onClick={() => void run(async () => {
                try { await m.onConfirm(); } catch (err) { notify(`操作失败：${err instanceof Error ? err.message : String(err)}`); } finally { closeInstance(m); }
              })}>{busy ? "执行中..." : m.confirmLabel}</button>
            </div>
          </>
        )}
      </Sheet>
    </>
  );
}
