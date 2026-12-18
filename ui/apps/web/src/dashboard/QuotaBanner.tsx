import { getQuotaThreshold } from "@ownline/core-sdk";
import { nodes, quota, serverViews, settings, traffic } from "./state";

function renderSparklinePoints(series: number[]): string {
  if (series.length < 2) return "";
  const max = Math.max(...series, 1);
  const w = 300;
  const h = 44;
  return series
    .map((v, i) => {
      const x = (i / (series.length - 1)) * w;
      const y = h - (v / max) * (h - 6) - 3;
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(" ");
}

export function QuotaBanner() {
  const guards = quota.value.guards || [];
  const threshold = getQuotaThreshold(quota.value, settings.value.quota_threshold);
  const servers = serverViews.value;
  const lineCount = nodes.value.length;

  const dailyRaw = (traffic.value.daily as Array<{ gb?: number; bytes?: number }> | undefined) || [];
  const series = dailyRaw.slice(-14).map((d) =>
    typeof d.gb === "number" ? d.gb : typeof d.bytes === "number" ? d.bytes / 1e9 : 0,
  );

  if (guards.length === 0 && series.length < 2) return null;

  const worst = guards.reduce(
    (acc, g) => ((g.percent ?? 0) > (acc.percent ?? -1) ? g : acc),
    guards[0] || { name: "", ip: "", status: "ok", percent: 0, used_gb: 0, total_gb: 0 },
  );
  const pct = Math.min(100, Math.max(0, Number(worst.percent ?? 0)));
  const tone = worst.status === "tripped" || worst.paused ? "bad" : pct >= threshold ? "warn" : "";

  const relayCount = servers.filter((s) => s.primary.role === "relay").length;
  const exitCount = servers.filter((s) => s.primary.role === "exit").length;
  const ispCount = servers.filter((s) => Boolean(s.isp?.server)).length;

  return (
    <section class={`banner ${tone}`} id="quota-summary-banner" aria-label="流量与拓扑概览">
      <div class="banner-row">
        <div>
          <strong>月度流量保护</strong>
          <span class="small muted" style="margin-left:8px">
            熔断阈值 <span class="mono">{threshold}%</span>
            {worst.name ? ` · 最高节点 ${worst.name}` : ""}
          </span>
        </div>
        <div class="small mono num">
          {worst.used_gb != null && worst.total_gb != null
            ? `${Number(worst.used_gb).toFixed(1)} / ${Number(worst.total_gb).toFixed(0)} GB (${pct.toFixed(1)}%)`
            : `${pct.toFixed(1)}%`}
        </div>
      </div>

      <div class="quota-bar" aria-hidden="true">
        <div class={`quota-fill ${tone}`} style={`width:${pct.toFixed(1)}%`} />
      </div>

      <div class="banner-row small muted">
        <span>
          拓扑：{servers.length} 台服务器
          {lineCount > servers.length ? ` · ${lineCount} 条线路` : ""}
          {relayCount > 0 ? ` · ${relayCount} 中转` : ""}
          {exitCount > 0 ? ` · ${exitCount} 落地` : ""}
          {ispCount > 0 ? ` · ${ispCount} 家宽` : ""}
        </span>
        {worst.reset_day ? <span>每月 {worst.reset_day} 日重置</span> : null}
      </div>

      {series.length >= 2 && (
        <svg class="spark-svg" viewBox="0 0 300 44" preserveAspectRatio="none" aria-label="近14日流量趋势">
          <polyline
            fill="none"
            stroke="var(--navy)"
            stroke-width="2"
            stroke-linecap="round"
            stroke-linejoin="round"
            points={renderSparklinePoints(series)}
          />
        </svg>
      )}
    </section>
  );
}
