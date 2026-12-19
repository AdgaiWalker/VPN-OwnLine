import { copyText, parseJsonResponse, requestJson } from "@ownline/core-sdk";
import type { BootstrapPayload, LogEntry, NodeRecord, QuotaGuardSummary, SettingsSummary, StatusSnapshot } from "@ownline/core-sdk";

export { copyText };

interface ApiOk {
  ok: boolean;
  error?: string;
  message?: string;
  job_id?: string;
  [key: string]: unknown;
}

const post = <T>(url: string, body: Record<string, unknown>) => requestJson<T>(url, { method: "POST", body });

export const dashboardApi = {
  async getBootstrap(): Promise<BootstrapPayload> {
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
    const data = await parseJsonResponse<BootstrapPayload & { error?: string }>(res);
    if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
    return data;
  },
  getLogs: () => requestJson<{ ok?: boolean; logs?: LogEntry[] | string; lines?: string[] }>("/api/logs"),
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
