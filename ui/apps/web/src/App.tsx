import React, { useCallback, useEffect, useMemo, useState } from "react";
import { HttpTransport, lookupError } from "@ownline/core-sdk";
import type {
  CloudProviderId,
  NodeRecord,
  QuotaGuardSummary,
  StatusSnapshot,
} from "@ownline/core-sdk";
import { ErrorCard } from "@ownline/ui-kit";

type SseState = "connecting" | "connected" | "degraded";

export function App() {
  const transport = useMemo(() => new HttpTransport(), []);
  const [nodes, setNodes] = useState<NodeRecord[]>([]);
  const [statusSnap, setStatusSnap] = useState<StatusSnapshot | null>(null);
  const [quota, setQuota] = useState<QuotaGuardSummary | null>(null);
  const [sseState, setSseState] = useState<SseState>("connecting");
  const [cloud, setCloud] = useState<CloudProviderId>("generic");
  const [errorCode, setErrorCode] = useState<string>("");
  const [loading, setLoading] = useState(false);

  const refreshData = useCallback(async () => {
    setLoading(true);
    try {
      const [nodeList, statusData, quotaData] = await Promise.all([
        transport.getNodes(),
        transport.getStatus(),
        transport.getQuotaGuard(),
      ]);
      setNodes(nodeList);
      setStatusSnap(statusData);
      setQuota(quotaData);
      const anyTrippedOrPaused = (quotaData.guards || []).some(
        (g) => Boolean(g.paused) || g.status === "tripped",
      );
      if (anyTrippedOrPaused) {
        setErrorCode("ERR_QUOTA_TRIPPED");
      } else {
        setErrorCode("");
      }
    } catch {
      setErrorCode("ERR_PANEL_UNREACHABLE");
    } finally {
      setLoading(false);
    }
  }, [transport]);

  useEffect(() => {
    let active = true;
    refreshData();
    const unsub = transport.subscribeEvents((ev) => {
      if (!active) return;
      if (ev.type === "ready") {
        setSseState("connected");
      } else if (ev.type === "error") {
        setSseState("degraded");
      }
    });
    return () => {
      active = false;
      unsub();
    };
  }, [transport, refreshData]);

  const resolvedError = useMemo(
    () => (errorCode ? lookupError(errorCode, cloud) : null),
    [errorCode, cloud],
  );

  const guards = quota?.guards || [];
  const usedGb = guards.reduce((acc, g) => acc + (typeof g.used_gb === "number" ? g.used_gb : 0), 0);
  const limitGb = guards.reduce((acc, g) => acc + (typeof g.total_gb === "number" && g.total_gb > 0 ? g.total_gb : 0), 0);
  const quotaPct = limitGb > 0 ? Math.min(100, Math.round((usedGb / limitGb) * 100)) : 0;
  const quotaTripped = guards.some((g) => Boolean(g.paused) || g.status === "tripped");
  const quotaEnabled = Boolean(quota?.ok && (quota?.watermarks?.tripped || guards.length > 0));

  const sseLabel =
    sseState === "connected"
      ? "SSE 实时通道已连接"
      : sseState === "degraded"
        ? "SSE 通道重连中"
        : "正在建立 SSE 通道";

  return (
    <main className="ownline-web-shell">
      <header className="ownline-card">
        <div className="ownline-qr-header">
          <div>
            <h1>OwnLine 控制台</h1>
            <p className="ownline-muted">
              状态快照：{statusSnap?.updated_at || statusSnap?.generated_at || "等待生成"}
            </p>
          </div>
          <div className="ownline-qr-actions">
            <span
              className="ownline-status-pill"
              data-state={sseState === "connected" ? "ok" : sseState === "degraded" ? "warn" : "idle"}
              role="status"
            >
              {sseLabel}
            </span>
            <button
              type="button"
              className="ownline-btn-secondary"
              onClick={refreshData}
              disabled={loading}
            >
              {loading ? "刷新中..." : "立即刷新"}
            </button>
          </div>
        </div>
      </header>

      <section className="ownline-card" aria-label="流量配额保护概览">
        <div className="ownline-qr-header">
          <h2>流量配额保护（Quota Guard）</h2>
          <span
            className="ownline-status-pill"
            data-state={quotaTripped ? "err" : quotaEnabled ? "ok" : "idle"}
          >
            {quotaTripped ? "已熔断暂停" : quotaEnabled ? "保护开启中" : "未启用或待同步"}
          </span>
        </div>
        <p className="ownline-muted">
          {limitGb > 0
            ? `本月已用 ${usedGb.toFixed(2)} GB / 阈值 ${limitGb.toFixed(2)} GB（${quotaPct}%）`
            : "当前未配置月度流量阈值，可在管理配置中开启防超额熔断。"}
        </p>
        {limitGb > 0 && (
          <div
            className="ownline-pw-meter"
            role="progressbar"
            aria-label="月度流量配额使用率"
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={quotaPct}
          >
            <div
              className="ownline-pw-meter-fill"
              data-level={quotaTripped ? "weak" : quotaPct >= 80 ? "fair" : "strong"}
              style={{ width: `${quotaPct}%` }}
            />
          </div>
        )}
      </section>

      <section className="ownline-card" aria-label="节点列表">
        <div className="ownline-qr-header">
          <h2>节点概览</h2>
          <span className="ownline-muted">共 {nodes.length} 个节点</span>
        </div>
        {nodes.length === 0 ? (
          <p className="ownline-muted">暂无节点记录，请通过桌面端向导或 CLI 添加节点。</p>
        ) : (
          <ul className="ownline-port-list" aria-label="已纳管节点">
            {nodes.map((node) => (
              <li
                key={node.name}
                data-status={
                  node.cleanup_pending ? "blocked" : node.enabled ? "open" : "uncertain"
                }
              >
                <span>
                  {node.name} ({node.host}:{node.port})
                </span>
                <span>
                  {node.type.toUpperCase()} / {node.role} /{" "}
                  {node.cleanup_pending ? "待清理" : node.enabled ? node.health || "正常" : "已停用"}
                </span>
              </li>
            ))}
          </ul>
        )}
      </section>

      {resolvedError && (
        <div style={{ display: "grid", gap: "8px" }}>
          <div>
            <label htmlFor="web-cloud-select">排查指引对应云厂商：</label>
            <select
              id="web-cloud-select"
              value={cloud}
              onChange={(e) => setCloud(e.target.value as CloudProviderId)}
            >
              <option value="generic">通用云服务器</option>
              <option value="oracle">Oracle Cloud</option>
              <option value="tencent">腾讯云轻量</option>
              <option value="aliyun">阿里云</option>
            </select>
          </div>
          <ErrorCard resolved={resolvedError} />
        </div>
      )}
    </main>
  );
}
