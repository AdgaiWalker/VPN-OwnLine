import { computed, signal } from "@preact/signals";
import { extractUsername, loadSwrSnapshot, saveSwrSnapshot } from "@ownline/core-sdk";
import type { BootstrapPayload, NodeRecord, QuotaGuardSummary, SettingsSummary, StatusSnapshot } from "@ownline/core-sdk";
import { dashboardApi } from "./api";

export type DashboardScene = "dashboard" | "setup";
export type ActiveModal =
  | null
  | { kind: "client-hub" }
  | { kind: "qr" }
  | { kind: "relay"; nodeName: string }
  | { kind: "isp"; nodeName: string }
  | { kind: "settings" }
  | { kind: "account" }
  | { kind: "backup"; mode: "export" | "import"; fileText?: string }
  | { kind: "feedback" }
  | { kind: "confirm"; title: string; message: string; confirmLabel: string; danger?: boolean; onConfirm: () => Promise<void> | void };

export interface InstallTaskState {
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

let inFlightRefresh: Promise<void> | null = null;
export async function refreshBootstrap(): Promise<void> {
  if (inFlightRefresh) return inFlightRefresh;
  inFlightRefresh = (async () => {
    try {
      const data = await dashboardApi.getBootstrap();
      applyBootstrap(data);
      saveSwrSnapshot(data);
    } catch (err) {
      loadError.value = err instanceof Error ? err.message : String(err);
      loading.value = false;
    } finally {
      inFlightRefresh = null;
    }
  })();
  return inFlightRefresh;
}

export const scene = signal<DashboardScene>("dashboard");
export const activeModal = signal<ActiveModal>(null);
export const loading = signal<boolean>(true);
export const loadError = signal<string>("");
export const user = signal<string>("admin");
export const settings = signal<SettingsSummary>({});
export const nodes = signal<NodeRecord[]>([]);
export const quota = signal<QuotaGuardSummary>({ ok: false, guards: [] });
export const status = signal<StatusSnapshot>({ ok: false });
export const traffic = signal<Record<string, unknown>>({});
export const localRtt = signal<Record<string, number | null>>({});
export const logsText = signal<string>("");
export const logsLoading = signal<boolean>(false);
export const toastMsg = signal<string>("");
export const hasUpdate = signal<boolean>(false);
export const installTask = signal<InstallTaskState | null>(null);
export const expandedNode = signal<string>("");
export const opsOpen = signal<boolean>(false);

export const enabledNodes = computed(() => nodes.value.filter((n) => n.enabled !== false));
export const subUrl = computed(() => {
  if (settings.value.sub_url) return settings.value.sub_url;
  const tok = settings.value.sub_token;
  if (!tok || typeof window === "undefined") return "";
  return `${window.location.origin}/s/${tok}`;
});

export const healthSummary = computed(() => {
  if (loadError.value) return { level: "bad" as const, text: "连接异常" };
  if (loading.value && nodes.value.length === 0) return { level: "muted" as const, text: "连接中..." };
  const list = nodes.value;
  if (list.length === 0) return { level: "warn" as const, text: "未接入节点" };
  const tripped = (quota.value.guards || []).some((g) => g.status === "tripped" || g.paused);
  if (tripped) return { level: "bad" as const, text: "流量已熔断" };
  const warn = (quota.value.guards || []).some((g) => g.status === "warning");
  if (warn) return { level: "warn" as const, text: "流量预警" };
  const unhealthy = list.some((n) => n.health && n.health !== "ok" && n.health !== "healthy" && n.health !== "online");
  if (unhealthy) return { level: "warn" as const, text: "部分节点待检查" };
  return { level: "ok" as const, text: `正常 · ${list.length} 节点` };
});

let toastTimer: ReturnType<typeof setTimeout> | null = null;
export function notify(msg: string) {
  toastMsg.value = msg;
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    toastMsg.value = "";
  }, 4000);
}

function applyBootstrap(data: BootstrapPayload) {
  const uname = extractUsername(data.user);
  if (uname) user.value = uname;
  if (data.settings) settings.value = data.settings;
  if (Array.isArray(data.nodes)) nodes.value = data.nodes;
  if (data.quota) quota.value = data.quota;
  if (data.status) status.value = data.status;
  if (data.traffic) traffic.value = data.traffic;
  loadError.value = "";
  loading.value = false;
}

export async function fetchLogsLazy(): Promise<void> {
  logsLoading.value = true;
  try {
    const res = await dashboardApi.getLogs();
    if (typeof res.logs === "string") logsText.value = res.logs;
    else if (Array.isArray(res.lines)) logsText.value = res.lines.join("\n");
    else logsText.value = "(暂无日志)";
  } catch (err) {
    logsText.value = `日志加载失败: ${err instanceof Error ? err.message : String(err)}`;
  } finally {
    logsLoading.value = false;
  }
}

let lastPingAt = 0;
export async function probeLocalLatency(force = false): Promise<void> {
  const now = Date.now();
  if (!force && now - lastPingAt < 15000) return;
  lastPingAt = now;
  try {
    const res = await dashboardApi.postPing();
    if (res.results && typeof res.results === "object") {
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
      const done = Boolean(res.done || res.status === "done" || res.status === "succeeded" || res.status === "failed");
      const failed = Boolean(res.status === "failed" || res.error);
      installTask.value = {
        ...cur,
        message: res.error || res.message || res.status || "执行中...",
        done,
        failed,
      };
      if (done) {
        if (jobTimer) clearInterval(jobTimer);
        jobTimer = null;
        await refreshBootstrap();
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

export function startLiveSync(): () => void {
  let es: EventSource | null = null;
  if (typeof EventSource !== "undefined") {
    es = new EventSource("/api/events");
    es.addEventListener("ready", () => {
      // SSE channel established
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
