import { Icon } from "@ownline/ui-kit";
import { getQuotaThreshold } from "@ownline/core-sdk";
import { loading, nodes, quota, serverViews, settings, traffic } from "./state";

function renderSparklinePoints(series: number[]): string {
  if (series.length < 2) return "";
  const max = Math.max(...series, 1);
  const w = 300;
  const h = 36;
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

  if (guards.length === 0 && series.length < 2) {
    if (!loading.value) return null;
    return (
      <section class="quota-band quota-skeleton" aria-hidden="true">
        <div class="quota-main">
          <span class="skel-text" style="width:72px" />
          <span class="skel-text" style="width:190px;height:24px" />
        </div>
        <div class="quota-bar" />
        <div class="quota-foot">
          <span class="skel-text" style="width:120px" />
          <span class="skel-text" style="width:180px" />
        </div>
      </section>
    );
  }

  const worst = guards.reduce(
    (acc, g) => ((g.percent ?? 0) > (acc.percent ?? -1) ? g : acc),
    guards[0] || { name: "", ip: "", status: "ok", percent: 0, used_gb: 0, total_gb: 0 },
  );
  const pct = Math.min(100, Math.max(0, Number(worst.percent ?? 0)));
  const tone = worst.status === "tripped" || worst.paused ? "bad" : pct >= threshold ? "warn" : "";

  const relayCount = servers.filter((s) => s.primary.role === "relay").length;
  const exitCount = servers.filter((s) => s.primary.role === "exit").length;
  const ispCount = servers.filter((s) => Boolean(s.isp?.server)).length;

  const valueText =
    worst.used_gb != null && worst.total_gb != null
      ? `${Number(worst.used_gb).toFixed(1)} / ${Number(worst.total_gb).toFixed(0)} GB`
      : `${pct.toFixed(1)}%`;

  return (
    <section class={`quota-band ${tone}`} id="quota-summary-banner" aria-label="流量概览">
      <div class="quota-main">
        <span class="quota-label">月度流量</span>
        <span class="quota-value mono num">
          {valueText}
          {worst.used_gb != null && worst.total_gb != null && (
            <span class="quota-pct num"> {pct.toFixed(1)}%</span>
          )}
        </span>
      </div>

      <div class="quota-bar" aria-hidden="true">
        <div class={`quota-fill ${tone}`} style={`transform:scaleX(${(pct / 100).toFixed(3)})`} />
      </div>

      <div class="quota-foot">
        <div class="quota-topo small muted">
          <span class="meta-item" title="服务器">
            <Icon name="server" size={13} />
            <span class="num">{servers.length}</span>
          </span>
          {lineCount > servers.length && (
            <span class="meta-item" title="线路">
              <Icon name="globe" size={13} />
              <span class="num">{lineCount}</span>
            </span>
          )}
          {relayCount > 0 && (
            <span class="meta-item">
              <span class="num">{relayCount}</span>
              <span>中转</span>
            </span>
          )}
          {exitCount > 0 && (
            <span class="meta-item">
              <span class="num">{exitCount}</span>
              <span>落地</span>
            </span>
          )}
          {ispCount > 0 && (
            <span class="meta-item" title="家宽">
              <Icon name="home" size={13} />
              <span class="num">{ispCount}</span>
            </span>
          )}
        </div>
        <div class="quota-facts small muted">
          <span>
            阈值 <span class="mono num">{threshold}%</span>
          </span>
          {worst.name && <span>最高 <span>{worst.name}</span></span>}
          {worst.reset_day ? <span>每月 {worst.reset_day} 日重置</span> : null}
        </div>
      </div>

      {series.length >= 2 && (
        <svg class="spark-svg" viewBox="0 0 300 36" preserveAspectRatio="none" aria-label="近14日流量趋势">
          <polyline
            fill="none"
            stroke="var(--navy)"
            stroke-width="1.75"
            stroke-linecap="round"
            stroke-linejoin="round"
            points={renderSparklinePoints(series)}
          />
        </svg>
      )}
    </section>
  );
}
