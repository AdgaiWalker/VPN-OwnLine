import { copyText, parseJsonResponse, requestJson } from "../sdk";
import type { BootstrapPayload, LogEntry, NodeRecord, QuotaGuardSummary, SettingsSummary, StatusSnapshot } from "../sdk";

export { copyText };

export type BillingMode = "package" | "prepaid" | "unlimited";
export type BillingDirection = "tx_only" | "rx_only" | "rx_plus_tx" | "max_rx_tx" | "min_rx_tx";
export type BillingCycleMode = "monthly" | "fixed_days" | "manual";
export type MeterKind = "provider_meter" | "nic_meter" | "unmetered";

export interface BillingCycleConfig {
  mode: BillingCycleMode;
  reset_day: number;
  reset_time?: string;
  interval_days?: number;
  anchor_at?: string | null;
  timezone?: string;
}

export interface BillingTopupRecord {
  at: string;
  amount: number;
  note?: string;
}

export interface HostBillingRule {
  mode: BillingMode;
  direction: BillingDirection;
  currency?: string;
  cycle: BillingCycleConfig;
  package_limit_gb?: number;
  monthly_fee?: number;
  balance_anchor: {
    amount: number;
    cost_at_anchor?: number;
    updated_at?: string;
  };
  free_tier_gb?: number;
  unit_price_per_gb?: number;
  monthly_budget_cap?: number;
  min_balance_stop?: number;
  warn_pct?: number;
  trip_pct?: number;
  auto_pause: boolean;
  calibration?: {
    offset_rx_bytes?: number;
    offset_tx_bytes?: number;
    updated_at?: string;
    note?: string;
  };
  topups?: BillingTopupRecord[];
  updated_at?: string;
}

export interface NetworkDiagResult {
  ok: boolean;
  node: string;
  node_type?: string;
  host: string;
  probe_vantage: string;
  remote_node?: boolean;
  pending_apply?: boolean;
  scope_note?: string;
  has_isp: boolean;
  isp_ai_only: boolean;
  isp_udp: boolean;
  kernel_tuning?: {
    congestion_control?: string;
    qdisc?: string;
    rmem_max?: number;
    bbr_active: boolean;
    host_scope?: string;
    is_system_default?: boolean;
  };
  node_tcp: {
    ok: boolean;
    host: string;
    port: number;
    samples: number;
    planned?: number;
    attempted?: number;
    succeeded?: number;
    protocol_note?: string;
    min_ms: number;
    avg_ms: number;
    max_ms: number;
    timed_out?: boolean;
    error?: string;
  };
  direct_egress: {
    ok: boolean;
    vantage?: string;
    failure_stage?: string;
    exit_ip?: string;
    colo?: string;
    http_status?: number;
    rate_limited?: boolean;
    cold_ttfb_ms: number;
    warm_rtt_ms: number;
    warm_attempted?: boolean;
    warm_ok?: boolean;
    reused_conn?: boolean;
    avg_mbps: number;
    steady_mbps: number;
    bytes: number;
    expected_bytes?: number;
    timed_out?: boolean;
    error?: string;
  };
  isp_egress?: {
    ok: boolean;
    vantage?: string;
    failure_stage?: string;
    exit_ip?: string;
    colo?: string;
    http_status?: number;
    rate_limited?: boolean;
    cold_ttfb_ms: number;
    warm_rtt_ms: number;
    warm_attempted?: boolean;
    warm_ok?: boolean;
    reused_conn?: boolean;
    avg_mbps: number;
    steady_mbps: number;
    bytes: number;
    expected_bytes?: number;
    timed_out?: boolean;
    error?: string;
  };
  verdict: {
    code: string;
    severity: "ok" | "warn" | "bad";
    summary: string;
    warnings?: string[];
    recommendations?: string[];
  };
}

export interface BillingStatus {
  mode: BillingMode;
  direction: BillingDirection;
  currency: string;
  effective_rx_bytes: number;
  effective_tx_bytes: number;
  billed_bytes: number;
  effective_rx_gb: number;
  effective_tx_gb: number;
  has_directional?: boolean;
  directional_rx_gb?: number | null;
  directional_tx_gb?: number | null;
  billed_gb: number;
  billable_gb: number;
  limit_gb?: number;
  cycle_cost: number;
  monthly_fee?: number;
  remaining_balance?: number;
  min_balance_stop?: number;
  monthly_budget_cap?: number;
  percent: number;
  warn_pct: number;
  trip_pct: number;
  state: "ok" | "warning" | "tripped" | string;
  should_pause: boolean;
  auto_pause: boolean;
  reason?: string;
  remaining_allowance_bytes: number;
}

export interface BillingHostEntry {
  host: string;
  name: string;
  role: string;
  local: boolean;
  meter_kind?: MeterKind;
  meter_online?: boolean;
  proxy_online?: boolean;
  has_directional?: boolean;
  can_attach_agent?: boolean;
  stale?: boolean;
  provider_source?: string;
  rule_configured: boolean;
  agent_registered: boolean;
  agent_online: boolean;
  agent_version?: string;
  agent_arch?: string;
  agent_capabilities?: string[];
  agent_self_update?: boolean;
  agent_config_pull?: boolean;
  agent_upgrade_status?: "up_to_date" | "syncing" | "failed" | "manual_upgrade_needed" | "";
  agent_upgrade_error?: string;
  last_seen_at?: string;
  singbox_active: boolean;
  quota_paused: boolean;
  manual_paused: boolean;
  data_source: string;
  cycle_start_at?: string;
  cycle_end_at?: string;
  rule: HostBillingRule;
  status: BillingStatus;
}

export interface BillingFleetTotal {
  host_count: number;
  online_agents: number;
  proxy_online_hosts?: number;
  metered_hosts?: number;
  metered_online_hosts?: number;
  unmetered_hosts?: number;
  provider_meter_hosts?: number;
  nic_meter_hosts?: number;
  has_directional?: boolean;
  directional_partial?: boolean;
  meter_stale?: boolean;
  this_cycle_rx_gb: number;
  this_cycle_tx_gb: number;
  directional_rx_gb?: number | null;
  directional_tx_gb?: number | null;
  this_cycle_billed_gb: number;
  by_role_billed_gb: Record<string, number>;
  mixed_relay_and_exit: boolean;
  estimated_cost_by_currency: Record<string, number>;
}

export interface BillingPayload {
  ok: boolean;
  fleet_total: BillingFleetTotal;
  hosts: Record<string, BillingHostEntry>;
}

export type BootstrapWithBilling = BootstrapPayload & {
  billing?: BillingPayload | null;
};

interface ApiOk {
  ok: boolean;
  error?: string;
  message?: string;
  job_id?: string;
  [key: string]: unknown;
}

const post = <T>(url: string, body: Record<string, unknown>) => requestJson<T>(url, { method: "POST", body });

export const dashboardApi = {
  async getBootstrap(): Promise<BootstrapWithBilling> {
    const res = await fetch("/api/bootstrap", { credentials: "same-origin", cache: "no-store" });
    if (res.status === 404) {
      const [nodes, status, quota, settings] = await Promise.all([
        requestJson<NodeRecord[]>("/api/nodes").catch(() => []),
        requestJson<StatusSnapshot>("/api/status.json").catch(() => ({ ok: false })),
        requestJson<QuotaGuardSummary>("/api/quota/guard").catch(() => ({ ok: false, guards: [] })),
        requestJson<SettingsSummary>("/api/settings").catch(() => ({})),
      ]);
      return { ok: true, nodes, status, quota, settings };
    }
    const data = await parseJsonResponse<BootstrapWithBilling & { error?: string }>(res);
    if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
    return data;
  },
  getBilling: () => requestJson<BillingPayload>("/api/billing"),
  postBillingRule: (body: { host: string; rule: Partial<HostBillingRule> }) =>
    post<{ ok: boolean; host: string; rule: HostBillingRule; status: BillingStatus }>("/api/billing/rule", body),
  postBillingTopup: (body: { host: string; amount: number; note?: string }) =>
    post<{ ok: boolean; host: string; rule: HostBillingRule; status: BillingStatus }>("/api/billing/topup", body),
  postBillingCalibrate: (body: {
    host: string;
    target_rx_gb?: number;
    target_tx_gb?: number;
    target_total_gb?: number;
    actual_balance?: number;
    note?: string;
  }) => post<{ ok: boolean; host: string; rule: HostBillingRule; status: BillingStatus }>("/api/billing/calibrate", body),
  postBillingResume: (body: { host: string; paused: boolean }) =>
    post<{ ok: boolean; host: string; manual_paused: boolean; status: BillingStatus }>("/api/billing/resume", body),
  postAttachAgent: (body: { host?: string; name?: string }) =>
    post<{ ok: boolean; node?: string; host?: string; command?: string; expires_in?: number; error?: string }>(
      "/api/node/attach-agent",
      body,
    ),
  getLogs: (params?: { level?: string; src?: string; limit?: number }) => {
    const qs = new URLSearchParams();
    if (params?.level && params.level !== "ALL") qs.set("level", params.level);
    if (params?.src && params.src !== "ALL") qs.set("src", params.src);
    if (typeof params?.limit === "number" && params.limit > 0) qs.set("limit", String(params.limit));
    const q = qs.toString();
    return requestJson<{ ok?: boolean; logs?: LogEntry[] | string; lines?: string[] }>(q ? `/api/logs?${q}` : "/api/logs");
  },
  getBackup: () => requestJson<Record<string, unknown>>("/api/backup"),
  postRestore: (body: Record<string, unknown>) => post<ApiOk>("/api/restore", body),
  postVerify: (name: string) =>
    post<{ ok?: boolean; message?: string; error?: string; result?: { health?: string; detail?: string; ms?: number } }>(
      "/api/verify",
      { name },
    ),
  postRepair: (body: { name?: string; all_bad?: boolean }) =>
    post<{
      ok?: boolean;
      all_ok?: boolean;
      message?: string;
      error?: string;
      results?: Array<{ name?: string; ok?: boolean; detail?: string; after?: string }>;
    }>("/api/repair", body),
  postPing: () =>
    post<{ ok?: boolean; status?: Record<string, unknown>; results?: Record<string, number | null>; exit_ip_updated?: boolean }>("/api/ping", {}),
  postRotate: () => post<{ ok?: boolean; url?: string; message?: string }>("/api/rotate", {}),
  postNodeCheck: (body: Record<string, unknown>) => post<ApiOk>("/api/node/check", body),
  postNodeDiagnose: (name: string, download_mb = 4, signal?: AbortSignal) =>
    requestJson<NetworkDiagResult>("/api/node/diagnose", { method: "POST", body: { name, download_mb }, signal }),
  postAddNode: (body: Record<string, unknown>) => post<ApiOk>("/api/addnode", body),
  postEditNode: (body: Record<string, unknown>) => post<ApiOk>("/api/editnode", body),
  postRemoveNode: (name: string, cleanup_confirmed: boolean) => post<ApiOk>("/api/removenode", { name, cleanup_confirmed }),
  postToggleHy2: (name: string, host: string, enabled: boolean) => post<ApiOk>("/api/hy2/toggle", { name, host, enabled }),
  postToggleWarp: (name: string, enabled: boolean) => post<ApiOk>("/api/warp/toggle", { name, enabled }),
  postRelayBind: (name: string, target: string, fallback = "") => post<ApiOk>("/api/relay/bind", { name, target, fallback }),
  postRelaySwitch: (name: string, target: string) => post<ApiOk>("/api/relay/switch", { name, target }),
  postRelayUnbind: (name: string) => post<ApiOk>("/api/relay/unbind", { name }),
  postRelayAutoPair: () => post<ApiOk>("/api/relay/auto-pair", {}),
  postQuotaSettings: (threshold: number) => post<ApiOk>("/api/quota/settings", { threshold }),
  postQuotaReconcile: (body: { official_gb: number; official_reset_day?: number; host?: string }) =>
    post<{
      ok?: boolean;
      panel_gb?: number;
      official_gb?: number;
      diff_gb?: number;
      official_reset_day?: number | null;
      message?: string;
      error?: string;
    }>("/api/quota/reconcile", body),
  postTencentInstances: (body: Record<string, unknown>) => post<{ ok?: boolean; instances?: Array<Record<string, unknown>> }>("/api/tencent/instances", body),
  postJoinToken: (body: Record<string, unknown>) => post<{ ok?: boolean; command?: string; url?: string }>("/api/node/join-token", body),
  postResetPw: (body: Record<string, unknown>) => post<ApiOk>("/api/resetpw", body),
  getJob: (jobId: string, isNodeJob = false) =>
    requestJson<{
      ok?: boolean;
      state?: string;
      step?: number;
      stepname?: string;
      status?: string;
      done?: boolean;
      message?: string;
      error?: string;
    }>(`${isNodeJob ? "/api/node/job" : "/api/job"}?id=${encodeURIComponent(jobId)}`),
  checkUpdate: () => requestJson<{ ok?: boolean; has_update?: boolean; latest_version?: string; changelog?: string }>("/api/system/check_update"),
  performUpgrade: (target_version = "latest") => post<ApiOk>("/api/system/upgrade", { target_version }),
  getUpgradeStatus: (jobId: string) =>
    requestJson<{ ok?: boolean; status?: string; version?: string; error?: string }>(
      `/api/system/upgrade-status?id=${encodeURIComponent(jobId)}`,
    ),
  postDomainChange: (domain: string) => post<ApiOk>("/api/domain/change", { domain }),
  postPasswordChange: (body: Record<string, unknown>) => post<ApiOk>("/api/password/change", body),
  postFeedback: (body: Record<string, unknown>) => post<ApiOk>("/api/feedback", body),
};
