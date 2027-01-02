import { useEffect, useRef, useState } from "preact/hooks";
import { useAsyncAction } from "../../kit";
import { dashboardApi } from "../api";
import type { NetworkDiagResult } from "../api";
import { isNetworkFailure, nodes, notify, refreshBootstrap, waitForConfirmed } from "../state";
import { syncApplied } from "./modalHelpers";

export function NetworkDiagBody({ nodeName, onClose }: { nodeName: string; onClose: () => void }) {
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
