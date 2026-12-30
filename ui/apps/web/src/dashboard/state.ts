import { computed, signal } from "@preact/signals";
import {
  extractStatusMap,
  extractUsername,
  formatLogEntries,
  groupServers,
  loadSwrSnapshot,
  saveSwrSnapshot,
} from "../sdk";
import type {
  NodeRecord,
  NodeStatusEntry,
  QuotaGuardSummary,
  SettingsSummary,
} from "../sdk";
import { dashboardApi } from "./api";
import type { BillingHostEntry, BillingPayload, BootstrapWithBilling } from "./api";

type DashboardScene = "dashboard" | "setup";
type ActiveModal =
  | null
  | { kind: "client-hub" }
  | { kind: "qr"; deviceId?: string }
  | { kind: "relay"; nodeName: string }
  | { kind: "isp"; nodeName: string }
  | { kind: "network-diag"; nodeName: string }
  | { kind: "billing"; host: string; nodeName?: string }
  | { kind: "attach-agent"; host: string; nodeName: string }
  | { kind: "settings" }
  | { kind: "account" }
  | { kind: "backup"; mode: "export" | "import"; fileText?: string }
  | { kind: "feedback" }
  | { kind: "confirm"; title: string; message: string; confirmLabel: string; danger?: boolean; onConfirm: () => Promise<void> | void };

interface InstallTaskState {
  jobId: string;
  isNodeJob: boolean;
  title: string;
  message: string;
  done: boolean;
  failed: boolean;
}

export function hydrateFromSwr(): boolean {
  const cached = loadSwrSnapshot();
  if (!cached || !Array.isArray(cached.nodes)) return false;
  applyBootstrap({
    ok: true,
    user: cached.user,
    password_required: cached.password_required,
    settings: cached.settings,
    nodes: cached.nodes,
    quota: cached.quota,
    status: cached.status,
    traffic: cached.traffic,
  });
  return true;
}

let inFlightRefresh: Promise<BootstrapWithBilling | null> | null = null;
let refreshEpoch = 0;
let bootstrapReqSeq = 0;
export async function refreshBootstrap(force = false): Promise<BootstrapWithBilling | null> {
  if (!force && inFlightRefresh) return inFlightRefresh;
  const epoch = refreshEpoch;
  const seq = ++bootstrapReqSeq;
  const p = (async (): Promise<BootstrapWithBilling | null> => {
    try {
      const data = await dashboardApi.getBootstrap();
      if (epoch !== refreshEpoch || seq !== bootstrapReqSeq) return null;
      applyBootstrap(data);
      saveSwrSnapshot(data);
      return data;
    } catch (err) {
      if (epoch !== refreshEpoch || seq !== bootstrapReqSeq) return null;
      loadError.value = err instanceof Error ? err.message : String(err);
      loading.value = false;
      return null;
    } finally {
      if (epoch === refreshEpoch && seq === bootstrapReqSeq) inFlightRefresh = null;
    }
  })();
  inFlightRefresh = p;
  return p;
}

export function isNetworkFailure(err: unknown): boolean {
  const msg = err instanceof Error ? err.message : String(err);
  return /failed to fetch|networkerror|load failed|network request failed|network error/i.test(msg);
}

// Changes that restart sing-box can drop the very connection that carries the
// HTTP response, so the request rejects with a network error even though the
// server already applied the change. Re-read fresh server snapshots for a while
// and only evaluate predicate on a live successful snapshot.
export async function waitForConfirmed(
  predicate: (snap?: BootstrapWithBilling) => boolean,
  timeoutMs = 9000,
): Promise<boolean> {
  const epoch = refreshEpoch;
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    await new Promise((resolve) => setTimeout(resolve, 700));
    if (epoch !== refreshEpoch) return false;
    const snap = await refreshBootstrap(true);
    if (epoch !== refreshEpoch) return false;
    if (!snap) continue;
    if (predicate(snap)) return true;
  }
  return false;
}

export const scene = signal<DashboardScene>("dashboard");
export const activeModal = signal<ActiveModal>(null);
export const loading = signal<boolean>(true);
export const loadError = signal<string>("");
export const user = signal<string>("admin");
export const settings = signal<SettingsSummary>({});
export const nodes = signal<NodeRecord[]>([]);
export const statusMap = signal<Record<string, NodeStatusEntry>>({});
export const quota = signal<QuotaGuardSummary>({ ok: false, guards: [] });
export const billing = signal<BillingPayload | null>(null);
export const traffic = signal<Record<string, unknown>>({});

export function findBillingHost(host: string): BillingHostEntry | undefined {
  const hosts = billing.value?.hosts;
  if (!hosts || !host) return undefined;
  if (hosts[host]) return hosts[host];
  const lower = host.trim().toLowerCase();
  return Object.values(hosts).find((h) => h.host.trim().toLowerCase() === lower);
}

export async function refreshBilling(): Promise<BillingPayload | null> {
  const epoch = refreshEpoch;
  try {
    const res = await dashboardApi.getBilling();
    if (epoch !== refreshEpoch) return null;
    if (res && res.ok) {
      billing.value = res;
      return res;
    }
    return null;
  } catch {
    return null;
  }
}
export const localRtt = signal<Record<string, number | null>>({});
export const logsText = signal<string>("");
export const logsLoading = signal<boolean>(false);
export const logLevelFilter = signal<"ALL" | "WARN,ERROR">("ALL");
export const logSrcFilter = signal<"ALL" | "CONTROL" | "METER" | "GUARD" | "AGENT">("ALL");
export const toastMsg = signal<string>("");
export const hasUpdate = signal<boolean>(false);
export const installTask = signal<InstallTaskState | null>(null);
export const expandedNode = signal<string>("");
export const opsOpen = signal<boolean>(false);

export const enabledNodes = computed(() => nodes.value.filter((n) => n.enabled !== false));
export const serverViews = computed(() =>
  groupServers(nodes.value, statusMap.value, quota.value, localRtt.value),
);
export const subUrl = computed(() => {
  if (settings.value.sub_url) return settings.value.sub_url;
  const tok = settings.value.sub_token;
  if (!tok || typeof window === "undefined") return "";
  return `${window.location.origin}/s/${tok}`;
});

export const healthSummary = computed(() => {
  if (loadError.value) return { level: "bad" as const, text: "连接异常" };
  if (loading.value && nodes.value.length === 0) return { level: "muted" as const, text: "连接中..." };
  const servers = serverViews.value;
  if (servers.length === 0) return { level: "warn" as const, text: "未接入节点" };
  const pending = quota.value.guards?.find((g) => g.pending)?.pending;
  if (pending) return { level: "bad" as const, text: pending === "stop" ? "熔断停服待确认" : "服务恢复待确认" };
  const billingHosts = billing.value?.ok && billing.value.hosts ? Object.values(billing.value.hosts) : [];
  const tripped =
    (quota.value.guards || []).some((g) => g.status === "tripped" || g.paused) ||
    billingHosts.some((h) => h.quota_paused || h.manual_paused || h.status?.state === "tripped");
  if (tripped) return { level: "bad" as const, text: "流量已熔断" };
  const warn =
    (quota.value.guards || []).some((g) => g.status === "warning") ||
    billingHosts.some((h) => h.status?.state === "warning");
  if (warn) return { level: "warn" as const, text: "流量预警" };
  const unhealthy = servers.some((s) => !s.healthy);
  if (unhealthy) return { level: "warn" as const, text: "部分节点待检查" };
  return { level: "ok" as const, text: `正常 · ${servers.length} 台服务器` };
});

let toastTimer: ReturnType<typeof setTimeout> | null = null;
export function notify(msg: string) {
  toastMsg.value = msg;
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    toastMsg.value = "";
  }, 4000);
}

function applyBootstrap(data: BootstrapWithBilling) {
  const uname = extractUsername(data.user);
  if (uname) user.value = uname;
  if (data.settings) settings.value = data.settings;
  if (Array.isArray(data.nodes)) nodes.value = data.nodes;
  if (data.status) {
    const parsedStatus = extractStatusMap(data.status);
    if (Object.keys(parsedStatus).length > 0) statusMap.value = parsedStatus;
  }
  if (data.quota) quota.value = data.quota;
  if (data.billing !== undefined) {
    billing.value = data.billing && data.billing.ok ? data.billing : null;
  }
  if (data.traffic) traffic.value = data.traffic;
  loadError.value = "";
  loading.value = false;
}

export function buildDiagnosticSummaryHeader(): string {
  const ver = settings.value.version || "unknown";
  const srvCount = serverViews.value.length;
  const lvl = logLevelFilter.value;
  const src = logSrcFilter.value;
  const lines = [
    `Evergreen Diagnostics | version=${ver} | servers=${srvCount} | filter=${lvl}/${src}`,
  ];
  const ft = billing.value?.ok ? billing.value.fleet_total : undefined;
  if (ft) {
    const proxyOnline = ft.proxy_online_hosts ?? ft.host_count;
    const meterOnline = ft.metered_online_hosts ?? ft.online_agents;
    const metered = ft.metered_hosts ?? ft.host_count;
    lines.push(
      `Fleet | proxy_online=${proxyOnline}/${ft.host_count} | meter_online=${meterOnline}/${metered} | billed_gb=${ft.this_cycle_billed_gb}`,
    );
  }
  lines.push("---");
  return lines.join("\n");
}

let logsReqSeq = 0;
export async function fetchLogsLazy(): Promise<void> {
  const seq = ++logsReqSeq;
  logsLoading.value = true;
  try {
    const res = await dashboardApi.getLogs({
      level: logLevelFilter.value,
      src: logSrcFilter.value,
    });
    if (seq !== logsReqSeq) return;
    logsText.value = formatLogEntries(res);
  } catch (err) {
    if (seq !== logsReqSeq) return;
    logsText.value = `日志加载失败: ${err instanceof Error ? err.message : String(err)}`;
  } finally {
    if (seq === logsReqSeq) logsLoading.value = false;
  }
}

let lastPingAt = 0;
export async function probeLocalLatency(force = false): Promise<void> {
  const now = Date.now();
  if (!force && now - lastPingAt < 15000) return;
  lastPingAt = now;
  try {
    const res = await dashboardApi.postPing();
    const parsed = extractStatusMap(res.status);
    if (Object.keys(parsed).length > 0) {
      statusMap.value = { ...statusMap.value, ...parsed };
      const nextRtt: Record<string, number | null> = { ...localRtt.value };
      for (const [name, entry] of Object.entries(parsed)) {
        const ms = entry.cn_ms ?? entry.ms ?? null;
        nextRtt[name] = typeof ms === "number" && Number.isFinite(ms) ? ms : null;
      }
      localRtt.value = nextRtt;
    } else if (res.results && typeof res.results === "object") {
      localRtt.value = res.results;
    }
  } catch {
    // non-fatal
  }
}

let jobTimer: ReturnType<typeof setInterval> | null = null;
export function trackInstallJob(jobId: string, title: string, isNodeJob = true) {
  if (jobTimer) clearInterval(jobTimer);
  installTask.value = { jobId, isNodeJob, title, message: "任务已提交，正在执行...", done: false, failed: false };
  const poll = async () => {
    const cur = installTask.value;
    if (!cur || cur.jobId !== jobId) return;
    try {
      const res = await dashboardApi.getJob(jobId, isNodeJob);
      const rawState = String(res.state || res.status || "").toLowerCase();
      const done = Boolean(
        res.done || rawState === "done" || rawState === "succeeded" || rawState === "failed" || rawState === "error",
      );
      const failed = Boolean(rawState === "failed" || rawState === "error" || res.error);
      installTask.value = {
        ...cur,
        message: res.error || res.message || res.stepname || rawState || "执行中...",
        done,
        failed,
      };
      if (done) {
        if (jobTimer) clearInterval(jobTimer);
        jobTimer = null;
        await refreshBootstrap(true);
      }
    } catch {
      // retry on next tick
    }
  };
  void poll();
  jobTimer = setInterval(poll, 2500);
}

export function dismissInstallJob() {
  if (jobTimer) clearInterval(jobTimer);
  jobTimer = null;
  installTask.value = null;
}

export function resetDashboardState() {
  refreshEpoch += 1;
  bootstrapReqSeq += 1;
  inFlightRefresh = null;
  lastPingAt = 0;
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = null;
  toastMsg.value = "";
  hasUpdate.value = false;
  scene.value = "dashboard";
  activeModal.value = null;
  expandedNode.value = "";
  opsOpen.value = false;
  loading.value = true;
  loadError.value = "";
  user.value = "admin";
  settings.value = {};
  nodes.value = [];
  statusMap.value = {};
  quota.value = { ok: false, guards: [] };
  billing.value = null;
  traffic.value = {};
  localRtt.value = {};
  logsReqSeq += 1;
  logsText.value = "";
  logsLoading.value = false;
  logLevelFilter.value = "ALL";
  logSrcFilter.value = "ALL";
  dismissInstallJob();
}

export function startLiveSync(): () => void {
  let es: EventSource | null = null;
  let seenReady = false;
  if (typeof EventSource !== "undefined") {
    es = new EventSource("/api/events");
    es.addEventListener("ready", () => {
      if (seenReady) void refreshBootstrap();
      seenReady = true;
    });
    es.addEventListener("update", () => {
      void refreshBootstrap();
    });
  }
  const timer = setInterval(() => {
    if (typeof document !== "undefined" && document.visibilityState === "hidden") return;
    void refreshBootstrap();
  }, 30000);
  const onVis = () => {
    if (document.visibilityState === "visible") void refreshBootstrap();
  };
  if (typeof document !== "undefined") {
    document.addEventListener("visibilitychange", onVis);
  }
  return () => {
    es?.close();
    clearInterval(timer);
    if (typeof document !== "undefined") {
      document.removeEventListener("visibilitychange", onVis);
    }
  };
}
