import { parseJsonResponse } from "@ownline/core-sdk";
import type { BootstrapPayload, NodeRecord, QuotaGuardSummary, SettingsSummary, StatusSnapshot } from "@ownline/core-sdk";

export async function copyText(text: string): Promise<boolean> {
  if (!text) return false;
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // fallback below
  }
  return false;
}

async function apiReq<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, { credentials: "same-origin", cache: "no-store", ...init });
  const data = await parseJsonResponse<T & { ok?: boolean; error?: string }>(res);
  if (!res.ok) {
    throw new Error((data && typeof data === "object" && data.error) || `HTTP ${res.status}`);
  }
  return data;
}

function postJson<T>(url: string, body: Record<string, unknown>): Promise<T> {
  return apiReq<T>(url, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}

export interface ApiOk {
  ok: boolean;
  error?: string;
  message?: string;
  job_id?: string;
  [key: string]: unknown;
}

export const dashboardApi = {
  async getBootstrap(): Promise<BootstrapPayload> {
    const res = await fetch("/api/bootstrap", { credentials: "same-origin", cache: "no-store" });
    if (res.status === 404) {
      const [nodes, status, quota, settings] = await Promise.all([
        apiReq<NodeRecord[]>("/api/nodes").catch(() => []),
        apiReq<StatusSnapshot>("/api/status.json").catch(() => ({ ok: false })),
        apiReq<QuotaGuardSummary>("/api/quota/guard").catch(() => ({ ok: false, guards: [] })),
        apiReq<SettingsSummary>("/api/settings").catch(() => ({})),
      ]);
      return { ok: true, nodes, status, quota, settings };
    }
    const data = await parseJsonResponse<BootstrapPayload & { error?: string }>(res);
    if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
    return data;
  },
  getLogs: () => apiReq<{ ok?: boolean; logs?: string; lines?: string[] }>("/api/logs"),
  getBackup: () => apiReq<Record<string, unknown>>("/api/backup"),
  postRestore: (payload: Record<string, unknown>) => postJson<ApiOk>("/api/restore", payload),
  postVerify: () => postJson<ApiOk>("/api/verify", {}),
  postRepair: () => postJson<ApiOk>("/api/repair", {}),
  postPing: () => postJson<{ ok?: boolean; results?: Record<string, number | null>; rtt_ms?: number }>("/api/ping", {}),
  postRotate: () => postJson<{ ok?: boolean; sub_url?: string; sub_token?: string; error?: string }>("/api/rotate", {}),
  postNodeCheck: (name: string) => postJson<ApiOk>("/api/node/check", { name }),
  postAddNode: (body: Record<string, unknown>) => postJson<ApiOk>("/api/addnode", body),
  postEditNode: (body: Record<string, unknown>) => postJson<ApiOk>("/api/editnode", body),
  postRemoveNode: (name: string, cleanupConfirmed: boolean) =>
    postJson<ApiOk>("/api/removenode", { name, cleanup_confirmed: cleanupConfirmed }),
  postToggleHy2: (name: string, host: string, enabled: boolean) =>
    postJson<ApiOk>("/api/hy2/toggle", { name, host, enabled }),
  postToggleWarp: (name: string, enabled: boolean) =>
    postJson<ApiOk>("/api/warp/toggle", { name, enabled }),
  postRelayBind: (name: string, target: string, fallback = "") =>
    postJson<ApiOk>("/api/relay/bind", { name, target, fallback }),
  postRelaySwitch: (name: string, target: string) =>
    postJson<ApiOk>("/api/relay/switch", { name, target }),
  postRelayUnbind: (name: string) => postJson<ApiOk>("/api/relay/unbind", { name }),
  postRelayAutoPair: () => postJson<ApiOk>("/api/relay/auto-pair", {}),
  postQuotaSettings: (threshold: number) => postJson<ApiOk>("/api/quota/settings", { threshold }),
  postQuotaReconcile: () => postJson<ApiOk>("/api/quota/reconcile", {}),
  postTencentInstances: (body: Record<string, unknown>) =>
    postJson<{ ok?: boolean; instances?: Array<Record<string, unknown>>; error?: string }>("/api/tencent/instances", body),
  postJoinToken: (body: Record<string, unknown>) =>
    postJson<{ ok?: boolean; command?: string; url?: string; token?: string; error?: string }>("/api/node/join-token", body),
  postResetPw: (body: Record<string, unknown>) => postJson<ApiOk>("/api/resetpw", body),
  getJob: (jobId: string, isNodeJob = false) =>
    apiReq<{ ok?: boolean; status?: string; done?: boolean; message?: string; error?: string; logs?: string }>(
      `${isNodeJob ? "/api/node/job" : "/api/job"}?id=${encodeURIComponent(jobId)}`,
    ),
  checkUpdate: () =>
    apiReq<{ ok?: boolean; has_update?: boolean; latest_version?: string; current_version?: string; changelog?: string; error?: string }>(
      "/api/system/check_update",
    ),
  performUpgrade: (targetVersion = "latest") =>
    postJson<ApiOk>("/api/system/upgrade", { target_version: targetVersion }),
  getUpgradeStatus: () => apiReq<{ ok?: boolean; status?: string; error?: string }>("/api/system/upgrade-status"),
  postDomainChange: (domain: string) => postJson<ApiOk>("/api/domain/change", { domain }),
  postPasswordChange: (body: Record<string, unknown>) => postJson<ApiOk>("/api/password/change", body),
  postFeedback: (body: Record<string, unknown>) => postJson<ApiOk>("/api/feedback", body),
  postUxEpisode: (body: Record<string, unknown>) =>
    postJson<ApiOk>("/api/ux/episode", body).catch(() => ({ ok: false })),
};
