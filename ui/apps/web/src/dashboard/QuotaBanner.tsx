import { Icon } from "@ownline/ui-kit";
import { getQuotaThreshold } from "@ownline/core-sdk";
import { loading, quota, settings, traffic } from "./state";
import { TrafficHeatmap } from "./TrafficHeatmap";

interface UsageRow {
  key: string;
  name: string;
  host: string;
  usedGB: number;
  totalGB: number;
  pct: number;
  status: string;
  paused: boolean;
  stale: boolean;
}

interface TrafficNode {
  start?: string;
  end?: string;
  stale?: boolean;
  name?: string;
  host?: string;
  used_gb?: unknown;
  total_gb?: unknown;
}

interface GuardLike {
  name?: string;
  ip?: string;
  host?: string;
  used_gb?: unknown;
  total_gb?: unknown;
  status?: string;
  paused?: boolean;
  stale?: boolean;
  reset_day?: number | null;
}

const RULER_TICKS = Array.from({ length: 41 }, (_, i) => i * 2.5);

function billingDate(value: unknown): Date | null {
  if (typeof value !== "string" || !/^\d{4}-\d{2}-\d{2}$/.test(value)) return null;
  const [year, month, day] = value.split("-").map(Number);
  const parsed = new Date(year, month - 1, day);
  return parsed.getFullYear() === year && parsed.getMonth() === month - 1 && parsed.getDate() === day ? parsed : null;
}

function cycleStats(resetDay: number | null | undefined, host: TrafficNode | undefined, asOf: unknown) {
  const now = billingDate(asOf) ?? new Date();
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  const daysInMonth = (y: number, m: number) => new Date(y, m + 1, 0).getDate();
  const start = billingDate(host?.start);
  const end = billingDate(host?.end);
  const dayIndex = (d: Date) => Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()) / 86400000;
  if (start && end && start <= today && end >= today && end > start) {
    return {
      elapsedDays: dayIndex(today) - dayIndex(start) + 1,
      daysLeft: dayIndex(end) - dayIndex(today),
      label: `账期 ${start.getMonth() + 1} 月 ${start.getDate()} 日至 ${end.getMonth() + 1} 月 ${end.getDate()} 日`,
    };
  }
  let anchor: Date;
  let next: Date;
  if (typeof resetDay === "number" && resetDay >= 1 && resetDay <= 31) {
    const thisDay = Math.min(resetDay, daysInMonth(today.getFullYear(), today.getMonth()));
    if (today.getDate() >= thisDay) {
      anchor = new Date(today.getFullYear(), today.getMonth(), thisDay);
      const ny = today.getMonth() === 11 ? today.getFullYear() + 1 : today.getFullYear();
      const nm = (today.getMonth() + 1) % 12;
      next = new Date(ny, nm, Math.min(resetDay, daysInMonth(ny, nm)));
    } else {
      const py = today.getMonth() === 0 ? today.getFullYear() - 1 : today.getFullYear();
      const pm = today.getMonth() === 0 ? 11 : today.getMonth() - 1;
      anchor = new Date(py, pm, Math.min(resetDay, daysInMonth(py, pm)));
      next = new Date(today.getFullYear(), today.getMonth(), thisDay);
    }
  } else {
    anchor = new Date(today.getFullYear(), today.getMonth(), 1);
    next = new Date(today.getFullYear(), today.getMonth() + 1, 1);
  }
  const elapsedDays = Math.max(1, dayIndex(today) - dayIndex(anchor) + 1);
  const daysLeft = Math.max(1, dayIndex(next) - dayIndex(today));
  return {
    elapsedDays,
    daysLeft,
    label: typeof resetDay === "number" && resetDay >= 1 && resetDay <= 31 ? `每月 ${resetDay} 日重置` : "自然月统计",
  };
}

function formatTotal(v: number): string {
  return Number.isInteger(v) ? v.toFixed(0) : v.toFixed(1);
}

export function QuotaBanner() {
  const guards = quota.value.guards || [];
  const threshold = getQuotaThreshold(quota.value, settings.value.quota_threshold);
  const trafficNodes = (traffic.value.nodes as Record<string, TrafficNode> | undefined) || {};

  const rows: UsageRow[] = [];
  for (const g of guards as GuardLike[]) {
    const used = Number(g.used_gb);
    const total = Number(g.total_gb);
    if (!Number.isFinite(used) || !Number.isFinite(total) || total <= 0) continue;
    const safeUsed = Math.max(0, used);
    rows.push({
      key: g.ip || g.host || g.name || `row-${rows.length}`,
      name: g.name || g.host || g.ip || "服务器",
      host: g.host || g.ip || "",
      usedGB: safeUsed,
      totalGB: total,
      pct: (safeUsed / total) * 100,
      status: g.status || "",
      paused: Boolean(g.paused),
      stale: Boolean(g.stale),
    });
  }
  if (rows.length === 0) {
    for (const [host, n] of Object.entries(trafficNodes)) {
      const used = Number(n.used_gb);
      const total = Number(n.total_gb);
      if (!Number.isFinite(used) || !Number.isFinite(total) || total <= 0) continue;
      const safeUsed = Math.max(0, used);
      rows.push({
        key: host || n.name || `row-${rows.length}`,
        name: n.name || host || "服务器",
        host,
        usedGB: safeUsed,
        totalGB: total,
        pct: (safeUsed / total) * 100,
        status: "",
        paused: false,
        stale: Boolean(n.stale),
      });
    }
  }

  if (rows.length === 0) {
    if (loading.value) {
      return (
        <section class="usage-section usage-skeleton" aria-hidden="true">
          <div class="usage-head">
            <span class="skel-text" style="width:126px;height:18px" />
          </div>
          <div class="usage-hero">
            <span class="skel-text" style="width:220px;height:46px" />
            <span class="skel-text" style="width:110px;height:24px" />
          </div>
          <div class="skel-block" />
          <div class="usage-bottom">
            <span class="skel-text" style="width:220px" />
            <span class="skel-text" style="width:84px" />
          </div>
        </section>
      );
    }
    return (
      <section class="usage-section usage-empty" id="quota-summary-banner" aria-labelledby="usage-title">
        <div class="usage-head">
          <h2 class="section-title" id="usage-title">
            <Icon name="gauge" size={16} />
            <span>流量使用状况</span>
          </h2>
        </div>
        {traffic.value.daily_source === "local_tx" && Array.isArray(traffic.value.daily) && traffic.value.daily.length > 0 ? (
          <>
            <p class="small muted">本机网卡发出流量估算，包含其他应用流量。云账单和配额尚未同步。</p>
            <TrafficHeatmap daily={traffic.value.daily} asOf={traffic.value.as_of} />
          </>
        ) : (
          <>
            <p class="small muted usage-empty-text">等待云账单同步，暂时无法判断配额。</p>
            {Array.isArray(traffic.value.daily) && traffic.value.daily.length > 0 && <TrafficHeatmap daily={traffic.value.daily} asOf={traffic.value.as_of} />}
          </>
        )}
      </section>
    );
  }

  const totalUsed = rows.reduce((sum, r) => sum + r.usedGB, 0);
  const totalCap = rows.reduce((sum, r) => sum + r.totalGB, 0);
  const rawPct = totalCap > 0 ? (totalUsed / totalCap) * 100 : 0;
  const displayPct = Math.max(0, rawPct);
  const fillRatio = Math.min(1, Math.max(0, rawPct / 100));
  const cycles = rows.map((row) => {
    const guard = guards.find((g) => g.ip === row.host);
    return cycleStats(typeof guard?.reset_day === "number" ? guard.reset_day : null, trafficNodes[row.host], traffic.value.as_of);
  });
  const cycle = cycles[0];
  const mixedCycles = cycles.some((c) => c.label !== cycle.label);
  const remaining = totalCap - totalUsed;
  const avgPerDay = rows.reduce((sum, row, i) => sum + row.usedGB / cycles[i].elapsedDays, 0);
  const warnAt = Math.max(1, threshold - 10);

  const rowTone = (r: UsageRow) =>
    r.paused || r.status === "tripped" ? "bad" : r.status === "warning" || r.pct >= warnAt ? "warn" : "";
  const tone = rows.some((r) => rowTone(r) === "bad")
    ? "bad"
    : rows.some((r) => rowTone(r) === "warn") || displayPct >= warnAt
      ? "warn"
      : "";
  const stale = (quota.value as { usage_fresh?: boolean }).usage_fresh === false || traffic.value.partial === true || rows.some((r) => r.stale);
  const thresholdPos = Math.min(100, Math.max(0, threshold));
  const ratioStyle = `transform:scaleX(${fillRatio.toFixed(4)})`;

  return (
    <section class="usage-section" id="quota-summary-banner" aria-labelledby="usage-title">
      <div class="usage-head">
        <h2 class="section-title" id="usage-title">
          <Icon name="gauge" size={16} />
          <span>流量使用状况</span>
        </h2>
        {stale && <span class="usage-stale small">用量待刷新</span>}
      </div>

      <div class="usage-hero">
        <div class="usage-statement">
          <span class="usage-eyebrow">本期已用</span>
          <div class="usage-figure">
            <span class="usage-used mono num">{totalUsed.toFixed(1)}</span>
            <span class="usage-unit">GB</span>
            <span class="usage-total mono num">/ {formatTotal(totalCap)} GB</span>
          </div>
        </div>
        <div class="usage-aside">
          <span class={`usage-pct mono num ${tone}`}>
            {displayPct.toFixed(1)}
            <small>%</small>
          </span>
          <span class="usage-remain small">
            剩余{" "}
            <span class={`mono num ${remaining < 0 ? "bad" : ""}`}>
              {remaining < 0 ? `超 ${Math.abs(remaining).toFixed(1)}` : remaining.toFixed(1)} GB
            </span>
          </span>
        </div>
      </div>

      <div class="usage-gauge">
        <div
          class="usage-track-wrap"
          role="progressbar"
          aria-label="账期流量使用进度"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.round(Math.min(100, displayPct) * 10) / 10}
        >
          <div class="usage-track">
            <div class={`usage-fill ${tone}`} style={ratioStyle} />
          </div>
          <span class="usage-threshold" style={`left:${thresholdPos.toFixed(1)}%`} aria-hidden="true" />
        </div>
        <div class="usage-ruler" aria-hidden="true">
          {RULER_TICKS.map((p, i) => (
            <span key={p} class={`usage-tick ${i % 10 === 0 ? "major" : ""}`} style={`left:${p}%`} />
          ))}
        </div>
        <div class="usage-ruler-labels mono num" aria-hidden="true">
          <span>0</span>
          <span>25</span>
          <span>50</span>
          <span>75</span>
          <span>100</span>
        </div>
      </div>

      <div class="usage-bottom">
        <dl class="usage-kpis">
          <div class="usage-kpi">
            <dt>周期日均</dt>
            <dd class="mono num">{avgPerDay.toFixed(1)} GB</dd>
          </div>
          <div class="usage-kpi">
            <dt>{mixedCycles ? "距最近重置" : "距重置"}</dt>
            <dd class="mono num">{Math.min(...cycles.map((c) => c.daysLeft))} 天</dd>
          </div>
          <div class="usage-kpi">
            <dt>熔断阈值</dt>
            <dd class="mono num">{threshold}%</dd>
          </div>
        </dl>
        <span class="usage-cycle small muted">{mixedCycles ? "各服务器账期不同" : cycle.label}</span>
      </div>

      <TrafficHeatmap daily={traffic.value.daily} asOf={traffic.value.as_of} />

      {rows.length > 1 && (
        <div class="usage-breakdown">
          <div class="usage-subhead">
            <span>按服务器分布</span>
            <span class="muted num">{rows.length} 台</span>
          </div>
          <div class="usage-rows">
            {rows.map((r) => {
              const t = rowTone(r);
              return (
                <div class="usage-row" key={r.key}>
                  <div class="usage-row-head">
                    <span class="usage-row-name">{r.name}</span>
                    <span class="usage-row-val mono num">
                      {r.usedGB.toFixed(1)} / {formatTotal(r.totalGB)} GB
                    </span>
                  </div>
                  <div class="usage-row-bar">
                    <div class="usage-row-track" aria-hidden="true">
                      <div
                        class={`usage-row-fill ${t}`}
                        style={`transform:scaleX(${Math.min(1, Math.max(0, r.pct / 100)).toFixed(4)})`}
                      />
                    </div>
                    <span class={`usage-row-pct mono num ${t}`}>{r.pct.toFixed(1)}%</span>
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}
    </section>
  );
}
