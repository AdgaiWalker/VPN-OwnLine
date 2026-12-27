import { Icon } from "@ownline/ui-kit";
import { getQuotaThreshold } from "@ownline/core-sdk";
import type { BillingHostEntry, MeterKind } from "./api";
import { activeModal, billing, loading, quota, serverViews, settings, traffic } from "./state";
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
  source?: string;
  meter_kind?: string;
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

function formatMoney(currency: string | undefined, amount: number): string {
  const cur = (currency || "USD").toUpperCase();
  const sign = amount < 0 ? "-" : "";
  const abs = Math.abs(amount).toFixed(2);
  if (cur === "USD") return `${sign}$${abs}`;
  if (cur === "CNY" || cur === "RMB") return `${sign}¥${abs}`;
  if (cur === "EUR") return `${sign}€${abs}`;
  return `${sign}${cur} ${abs}`;
}

function billingRoleLabel(role: string): string {
  if (role === "relay") return "中转";
  if (role === "standalone") return "直连";
  return "出口";
}

function billingModeLabel(mode: string): string {
  if (mode === "package") return "月包";
  if (mode === "prepaid") return "余额按量";
  return "不限";
}

function resolveMeterKind(h: BillingHostEntry): MeterKind {
  if (h.meter_kind === "provider_meter" || h.meter_kind === "nic_meter" || h.meter_kind === "unmetered") {
    return h.meter_kind;
  }
  if (h.data_source === "cloud_api" && !h.rule_configured) return "provider_meter";
  if (h.rule_configured || h.agent_registered || h.data_source === "agent" || h.data_source === "local_nic") {
    return "nic_meter";
  }
  return "unmetered";
}

function resolveHostDirectional(h: BillingHostEntry): boolean {
  if (typeof h.has_directional === "boolean") return h.has_directional;
  if (typeof h.status.has_directional === "boolean") return h.status.has_directional;
  return resolveMeterKind(h) === "nic_meter";
}

function billingHostTone(h: BillingHostEntry): "" | "warn" | "bad" {
  if (h.manual_paused || h.quota_paused || h.status.state === "tripped") return "bad";
  if (resolveMeterKind(h) === "unmetered") return "";
  if (h.status.state === "warning") return "warn";
  return "";
}

function FleetBillingBanner({
  hosts,
  stale,
}: {
  hosts: BillingHostEntry[];
  stale: boolean;
}) {
  const fleet = billing.value!.fleet_total;
  const billedTotal = Number(fleet?.this_cycle_billed_gb ?? 0);
  const hostCount = hosts.length;
  const proxyOnlineCount =
    typeof fleet?.proxy_online_hosts === "number"
      ? fleet.proxy_online_hosts
      : Math.min(hostCount, serverViews.value.filter((s) => s.healthy).length);
  const meteredHosts =
    typeof fleet?.metered_hosts === "number"
      ? fleet.metered_hosts
      : hosts.filter((h) => resolveMeterKind(h) !== "unmetered").length;
  const meteredOnline =
    typeof fleet?.metered_online_hosts === "number"
      ? fleet.metered_online_hosts
      : hosts.filter((h) => resolveMeterKind(h) !== "unmetered" && (h.meter_online ?? h.agent_online)).length;
  const unmeteredHosts =
    typeof fleet?.unmetered_hosts === "number"
      ? fleet.unmetered_hosts
      : Math.max(0, hostCount - meteredHosts);
  const hasDirectional =
    typeof fleet?.has_directional === "boolean"
      ? fleet.has_directional
      : hosts.some((h) => resolveHostDirectional(h));
  const directionalPartial = Boolean(fleet?.directional_partial);
  const rxTotal = Number((fleet?.directional_rx_gb ?? fleet?.this_cycle_rx_gb) ?? 0);
  const txTotal = Number((fleet?.directional_tx_gb ?? fleet?.this_cycle_tx_gb) ?? 0);
  const costEntries = Object.entries(fleet?.estimated_cost_by_currency || {})
    .filter(([, amt]) => Number.isFinite(Number(amt)) && Number(amt) > 0)
    .sort(([a], [b]) => a.localeCompare(b));
  const mixed = Boolean(fleet?.mixed_relay_and_exit);
  const exitBilled = fleet?.by_role_billed_gb?.exit;
  const relayBilled = fleet?.by_role_billed_gb?.relay;
  const sortedHosts = [...hosts].sort((a, b) => {
    if (a.local !== b.local) return a.local ? -1 : 1;
    return (a.name || a.host).localeCompare(b.name || b.host);
  });

  const headMetaText =
    unmeteredHosts > 0
      ? `代理 ${proxyOnlineCount}/${hostCount} 台在线 · 计量覆盖 ${meteredHosts}/${hostCount}${meteredOnline < meteredHosts ? ` · 计量 ${meteredOnline}/${meteredHosts} 在线` : ""}`
      : `代理 ${proxyOnlineCount}/${hostCount} 台在线 · 计量 ${meteredOnline}/${hostCount} 台在线`;

  return (
    <section class="usage-section billing-fleet-section" id="quota-summary-banner" aria-labelledby="usage-title">
      <div class="usage-head">
        <h2 class="section-title" id="usage-title">
          <Icon name="gauge" size={16} />
          <span>流量使用状况</span>
        </h2>
        <div class="billing-head-meta small">
          <span class="muted num">{headMetaText}</span>
          {stale && <span class="usage-stale">用量待刷新</span>}
        </div>
      </div>

      <div class="usage-hero">
        <div class="usage-statement">
          <span class="usage-eyebrow">全网本期计费</span>
          <div class="usage-figure">
            <span class="usage-used mono num">{billedTotal.toFixed(1)}</span>
            <span class="usage-unit">GB</span>
            {hasDirectional ? (
              <span class="usage-total mono num">
                {directionalPartial
                  ? `网卡计量 入 ${rxTotal.toFixed(1)} / 出 ${txTotal.toFixed(1)} GB（其余为云商官方口径）`
                  : `入 ${rxTotal.toFixed(1)} / 出 ${txTotal.toFixed(1)} GB`}
              </span>
            ) : (
              <span class="usage-total num">
                {meteredHosts > 0 ? `云商官方口径 · 覆盖 ${meteredHosts}/${hostCount} 台` : `尚未开启流量统计`}
              </span>
            )}
          </div>
        </div>
        {costEntries.length > 0 && (
          <div class="usage-cost-pills" aria-label="本月预估总花销">
            <span class="usage-eyebrow">本月预估</span>
            <span class="usage-cost-row mono num">
              {costEntries.map(([cur, amt], i) => (
                <span key={cur} class="usage-cost-pill">
                  {i > 0 && <span class="usage-cost-sep" aria-hidden="true">·</span>}
                  {cur} {Number(amt).toFixed(2)}
                </span>
              ))}
            </span>
          </div>
        )}
      </div>

      <div class="usage-bottom">
        <dl class="usage-kpis">
          {hasDirectional && (
            <>
              <div class="usage-kpi">
                <dt>本期出站</dt>
                <dd class="mono num">{txTotal.toFixed(1)} GB</dd>
              </div>
              <div class="usage-kpi">
                <dt>本期入站</dt>
                <dd class="mono num">{rxTotal.toFixed(1)} GB</dd>
              </div>
            </>
          )}
          {mixed && relayBilled != null && (
            <div class="usage-kpi">
              <dt>中转计费</dt>
              <dd class="mono num">{Number(relayBilled).toFixed(1)} GB</dd>
            </div>
          )}
          {mixed && exitBilled != null && (
            <div class="usage-kpi">
              <dt>出口计费</dt>
              <dd class="mono num">{Number(exitBilled).toFixed(1)} GB</dd>
            </div>
          )}
          <div class="usage-kpi">
            <dt>代理在线</dt>
            <dd class="mono num">{proxyOnlineCount} / {hostCount}</dd>
          </div>
          <div class="usage-kpi">
            <dt>计量覆盖</dt>
            <dd class="mono num">{meteredHosts} / {hostCount}</dd>
          </div>
          {meteredHosts > 0 && meteredOnline < meteredHosts && (
            <div class="usage-kpi">
              <dt>计量在线</dt>
              <dd class="mono num">{meteredOnline} / {meteredHosts}</dd>
            </div>
          )}
        </dl>
      </div>

      {mixed && (
        <p class="small muted usage-mixed-note">
          集群同时包含中转与出口节点，经中转流量会在中转机与落地机两端各自计费。
        </p>
      )}

      <TrafficHeatmap daily={traffic.value.daily} asOf={traffic.value.as_of} />

      <div class="usage-breakdown">
        <div class="usage-subhead">
          <span>按服务器分布</span>
          <span class="muted num">{sortedHosts.length} 台</span>
        </div>
        <div class="usage-rows billing-host-list">
          {sortedHosts.map((h) => {
            const st = h.status;
            const kind = resolveMeterKind(h);
            const meterOnline = h.meter_online ?? h.agent_online;
            const tone = billingHostTone(h);
            const rx = Number(st.effective_rx_gb ?? 0);
            const tx = Number(st.effective_tx_gb ?? 0);
            const billedGB = Number(st.billed_gb ?? 0);
            const limitGB = Number(st.limit_gb ?? 0);
            const pct = Number(st.percent ?? 0);
            const label = h.name || h.host;
            const canAttach =
              kind !== "provider_meter" &&
              (typeof h.can_attach_agent === "boolean" ? h.can_attach_agent : !h.local && !h.agent_registered);
            return (
              <div class="usage-row billing-host-row" key={h.host} data-billing-host={h.host} data-meter-kind={kind}>
                <div class="usage-row-head billing-host-head">
                  <div class="billing-host-id">
                    <span
                      class={`status-dot ${kind === "unmetered" ? "muted" : meterOnline ? "ok" : "warn"}`}
                      aria-hidden="true"
                    />
                    <span class="usage-row-name">{label}</span>
                    <span class="tag">{billingRoleLabel(h.role)}</span>
                    {kind === "provider_meter" ? (
                      <span class={`tag ${meterOnline ? "ok" : "warn"}`}>
                        {meterOnline ? "云商计量" : "云商待刷新"}
                      </span>
                    ) : kind === "unmetered" ? (
                      <span class="tag">未开启流量统计</span>
                    ) : (
                      <>
                        <span class={`tag ${meterOnline ? "ok" : "warn"}`}>
                          {meterOnline ? "计量在线" : "计量离线"}
                        </span>
                        <span class="tag billing-mode-tag">{billingModeLabel(st.mode)}</span>
                      </>
                    )}
                    {h.manual_paused ? (
                      <span class="tag bad">已暂停</span>
                    ) : h.quota_paused || st.state === "tripped" ? (
                      <span class="tag bad">已熔断</span>
                    ) : kind !== "unmetered" && st.state === "warning" ? (
                      <span class="tag warn">预警</span>
                    ) : null}
                  </div>
                  <div class="billing-host-right">
                    {kind === "provider_meter" ? (
                      <span class="usage-row-val num muted">官方口径 · 无分向</span>
                    ) : (
                      <>
                        {canAttach && (
                          <button
                            class="btn tiny billing-attach-btn"
                            type="button"
                            onClick={() => {
                              activeModal.value = { kind: "attach-agent", host: h.host, nodeName: label };
                            }}
                          >
                            开启流量统计
                          </button>
                        )}
                        {kind !== "unmetered" && (
                          <span class="usage-row-val mono num">
                            入 {rx.toFixed(1)} / 出 {tx.toFixed(1)} GB
                          </span>
                        )}
                      </>
                    )}
                    <button
                      class="btn tiny billing-edit-btn"
                      type="button"
                      onClick={() => {
                        activeModal.value = { kind: "billing", host: h.host, nodeName: label };
                      }}
                    >
                      计费设置
                    </button>
                  </div>
                </div>

                {kind === "unmetered" ? (
                  <div class="billing-host-detail muted">
                    代理正常服务中；如需查看该机流量或启用超限熔断，可随时一键接入轻量统计。
                  </div>
                ) : st.mode === "package" && limitGB > 0 ? (
                  <div class="usage-row-bar">
                    <span class="billing-host-detail mono num">
                      {billedGB.toFixed(1)} / {formatTotal(limitGB)} GB
                    </span>
                    <div class="usage-row-track" aria-hidden="true">
                      <div
                        class={`usage-row-fill ${tone}`}
                        style={`transform:scaleX(${Math.min(1, Math.max(0, pct / 100)).toFixed(4)})`}
                      />
                    </div>
                    <span class={`usage-row-pct mono num ${tone}`}>{pct.toFixed(1)}%</span>
                  </div>
                ) : st.mode === "prepaid" ? (
                  <div class="billing-host-prepaid">
                    <span class={`billing-host-detail mono num ${tone}`}>
                      剩余 {formatMoney(st.currency, Number(st.remaining_balance ?? 0))} · 本期 {formatMoney(st.currency, Number(st.cycle_cost ?? 0))}
                    </span>
                    {Number(st.monthly_budget_cap ?? 0) > 0 && (
                      <div class="usage-row-bar billing-inline-bar">
                        <div class="usage-row-track" aria-hidden="true">
                          <div
                            class={`usage-row-fill ${tone}`}
                            style={`transform:scaleX(${Math.min(1, Math.max(0, pct / 100)).toFixed(4)})`}
                          />
                        </div>
                        <span class={`usage-row-pct mono num ${tone}`}>{pct.toFixed(1)}%</span>
                      </div>
                    )}
                  </div>
                ) : (
                  <div class="billing-host-detail mono num muted">
                    计费 {billedGB.toFixed(1)} GB
                    {Number(st.monthly_fee ?? 0) > 0 ? ` · 月费 ${formatMoney(st.currency, Number(st.monthly_fee))}` : ""}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </div>
    </section>
  );
}

export function QuotaBanner() {
  const guards = quota.value.guards || [];
  const threshold = getQuotaThreshold(quota.value, settings.value.quota_threshold);
  const trafficNodes = (traffic.value.nodes as Record<string, TrafficNode> | undefined) || {};

  const billingData = billing.value;
  const billingHosts = billingData?.ok && billingData.hosts ? Object.values(billingData.hosts) : [];
  const hasExplicitMultiOrBilling = billingHosts.some(
    (h) => h.rule_configured || h.agent_registered || h.data_source === "agent",
  );
  const hasRealLocalTelemetry = billingHosts.some(
    (h) =>
      h.data_source === "local_nic" &&
      (h.status.billed_bytes > 0 || h.status.effective_rx_bytes > 0 || h.status.effective_tx_bytes > 0),
  );
  const hasLegacyCloudQuota =
    (guards as GuardLike[]).some((g) => {
      const total = Number(g.total_gb);
      return (
        Number.isFinite(total) &&
        total > 0 &&
        (g.source === undefined ||
          g.source === "" ||
          g.source === "cloud_api" ||
          g.source === "tencent_api" ||
          g.meter_kind === "provider_meter")
      );
    }) ||
    Object.values(trafficNodes).some((n) => {
      const total = Number(n.total_gb);
      return Number.isFinite(total) && total > 0;
    });

  const hasSingleRemoteUnmetered =
    billingHosts.length === 1 &&
    resolveMeterKind(billingHosts[0]) === "unmetered" &&
    (billingHosts[0].can_attach_agent ?? !billingHosts[0].local) === true &&
    !hasLegacyCloudQuota;

  // Pure legacy cloud-API single-server installs without explicit billing.json rules
  // or registered remote agents keep the classic cloud package gauge intact; any
  // configured billing rule, multi-node cluster, single remote unmetered host, or
  // real local NIC telemetry renders the unified FleetBillingBanner (which also
  // overlays cloud_api package metrics).
  const useFleetBanner =
    billingHosts.length > 0 &&
    (hasExplicitMultiOrBilling ||
      billingHosts.length > 1 ||
      hasSingleRemoteUnmetered ||
      (hasRealLocalTelemetry && !hasLegacyCloudQuota));
  if (useFleetBanner) {
    const stale =
      typeof billingData?.fleet_total?.meter_stale === "boolean"
        ? billingData.fleet_total.meter_stale
        : (quota.value as { usage_fresh?: boolean }).usage_fresh === false ||
          traffic.value.partial === true ||
          billingHosts.some((h) => h.agent_registered && !h.agent_online);
    return <FleetBillingBanner hosts={billingHosts} stale={stale} />;
  }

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
