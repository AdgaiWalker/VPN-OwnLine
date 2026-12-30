import type { BootstrapPayload } from "../types";

const LEGACY_SWR_STORAGE_KEY = "ownline_swr_v1";
const SWR_STORAGE_KEY = "ownline_swr_v2";
const SWR_MAX_AGE_MS = 10 * 60 * 1000;

interface SwrSnapshot {
  ts: number;
  user?: string;
  password_required?: boolean;
  nodes: BootstrapPayload["nodes"];
  status: BootstrapPayload["status"];
  quota: BootstrapPayload["quota"];
  traffic?: BootstrapPayload["traffic"];
  settings?: {
    domain?: string;
    version?: string;
    quota_threshold?: number;
    tencent_configured?: boolean;
    tencent_discovery?: boolean;
    backup_restore_supported?: boolean;
    node_check_supported?: boolean;
    probe_vantage?: string | null;
  };
}

export function extractUsername(raw: BootstrapPayload["user"]): string | undefined {
  if (typeof raw === "string") return raw.trim() || undefined;
  if (raw && typeof raw === "object" && typeof raw.username === "string") {
    return raw.username.trim() || undefined;
  }
  return undefined;
}

function sanitizePublicNodeForSwr(raw: BootstrapPayload["nodes"][number]): BootstrapPayload["nodes"][number] {
  const copy = { ...(raw as unknown as Record<string, unknown>) };
  delete copy.password;
  delete copy.obfs_password;
  delete copy.private_key;
  delete copy.control_secret;
  if (copy.isp && typeof copy.isp === "object") {
    const ispCopy = { ...(copy.isp as Record<string, unknown>) };
    delete ispCopy.username;
    delete ispCopy.password;
    copy.isp = ispCopy;
  }
  return copy as unknown as BootstrapPayload["nodes"][number];
}

export function sanitizeSwrSnapshot(payload: BootstrapPayload, nowMs: number = Date.now()): SwrSnapshot {
  const s = payload.settings || {};
  return {
    ts: nowMs,
    user: extractUsername(payload.user),
    password_required: Boolean(payload.password_required),
    nodes: Array.isArray(payload.nodes) ? payload.nodes.map(sanitizePublicNodeForSwr) : [],
    status: payload.status || {},
    quota: payload.quota || { ok: false, guards: [] },
    traffic: payload.traffic,
    settings: {
      domain: s.domain,
      version: s.version,
      quota_threshold: s.quota_threshold,
      tencent_configured: s.tencent_configured,
      tencent_discovery: s.tencent_discovery,
      backup_restore_supported: s.backup_restore_supported,
      node_check_supported: s.node_check_supported,
      probe_vantage: s.probe_vantage ?? null,
    },
  };
}

export function saveSwrSnapshot(
  payload: BootstrapPayload,
  storage?: Pick<Storage, "setItem" | "removeItem"> | null,
  nowMs: number = Date.now(),
): boolean {
  const store = storage ?? (typeof sessionStorage !== "undefined" ? sessionStorage : null);
  if (!store) return false;
  try {
    store.removeItem?.(LEGACY_SWR_STORAGE_KEY);
    const clean = sanitizeSwrSnapshot(payload, nowMs);
    store.setItem(SWR_STORAGE_KEY, JSON.stringify(clean));
    return true;
  } catch {
    return false;
  }
}

export function loadSwrSnapshot(
  storage?: Pick<Storage, "getItem" | "removeItem"> | null,
  nowMs: number = Date.now(),
): SwrSnapshot | null {
  const store = storage ?? (typeof sessionStorage !== "undefined" ? sessionStorage : null);
  if (!store) return null;
  try {
    store.removeItem?.(LEGACY_SWR_STORAGE_KEY);
    const raw = store.getItem(SWR_STORAGE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as SwrSnapshot;
    if (!parsed || typeof parsed.ts !== "number" || nowMs - parsed.ts > SWR_MAX_AGE_MS) {
      store.removeItem?.(SWR_STORAGE_KEY);
      return null;
    }
    if (Array.isArray(parsed.nodes)) {
      parsed.nodes = parsed.nodes.map(sanitizePublicNodeForSwr);
    }
    return parsed;
  } catch {
    return null;
  }
}
