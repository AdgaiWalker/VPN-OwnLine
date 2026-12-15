import { parseServerInput } from "./domain/ssh";
import type {
  BootstrapPayload,
  NodeRecord,
  OwnlineEvent,
  ParsedServerInput,
  PortProbeResult,
  QuotaGuardSummary,
  StatusSnapshot,
  Transport,
} from "./types";

interface WailsBridge {
  go?: {
    main?: {
      App?: {
        ParsePaste?: (raw: string) => Promise<ParsedServerInput>;
        ProbePorts?: (host: string, sshPort: number) => Promise<PortProbeResult[]>;
        GetStatus?: () => Promise<StatusSnapshot>;
        GetNodes?: () => Promise<NodeRecord[]>;
        GetQuotaGuard?: () => Promise<QuotaGuardSummary>;
      };
    };
  };
  runtime?: {
    EventsOn?: (name: string, cb: (data: Record<string, unknown>) => void) => () => void;
  };
}

function defaultPortProbePlan(sshPort = 22): PortProbeResult[] {
  const safeSsh = sshPort >= 1 && sshPort <= 65535 ? sshPort : 22;
  return [
    { port: safeSsh, proto: "tcp", status: "uncertain", error_code: "ERR_PORT_22_BLOCKED", latency_ms: 0 },
    { port: 80, proto: "tcp", status: "uncertain", error_code: "ERR_PORT_80_BLOCKED", latency_ms: 0 },
    { port: 443, proto: "tcp", status: "uncertain", error_code: "ERR_PORT_443_TCP_BLOCKED", latency_ms: 0 },
    { port: 443, proto: "udp", status: "uncertain", error_code: "ERR_PORT_443_UDP_BLOCKED", latency_ms: 0 },
    { port: 8443, proto: "tcp", status: "uncertain", error_code: "ERR_PORT_8443_BLOCKED", latency_ms: 0 },
  ];
}

export async function parseJsonResponse<T>(res: Response): Promise<T> {
  const raw = typeof res.text === "function" ? await res.text() : "";
  if (!raw) {
    if (typeof res.json === "function") {
      try {
        return (await res.json()) as T;
      } catch {
        // fall through
      }
    }
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return {} as T;
  }
  try {
    return JSON.parse(raw) as T;
  } catch {
    const snippet = raw.replace(/\s+/g, " ").trim().slice(0, 120);
    throw new Error(`HTTP ${res.status}: non-JSON response (${snippet})`);
  }
}

export async function requestJson<T>(
  url: string,
  opts: { method?: string; body?: unknown; timeoutMs?: number; signal?: AbortSignal } = {},
): Promise<T> {
  const ctrl = !opts.signal && opts.timeoutMs ? new AbortController() : null;
  const timer = ctrl && opts.timeoutMs ? setTimeout(() => ctrl.abort(), opts.timeoutMs) : null;
  try {
    const res = await fetch(url, {
      credentials: "same-origin",
      cache: "no-store",
      method: opts.method || (opts.body !== undefined ? "POST" : "GET"),
      ...(opts.body !== undefined
        ? { headers: { "Content-Type": "application/json" }, body: JSON.stringify(opts.body) }
        : {}),
      signal: opts.signal || ctrl?.signal,
    });
    const data = await parseJsonResponse<T & { error?: string; message?: string }>(res);
    if (!res.ok) {
      const err = new Error(
        (data && typeof data === "object" && (data.message || data.error)) || `HTTP ${res.status}`,
      ) as Error & { status?: number; data?: unknown };
      err.status = res.status;
      err.data = data;
      throw err;
    }
    return data;
  } finally {
    if (timer) clearTimeout(timer);
  }
}

export async function copyText(text: string): Promise<boolean> {
  if (!text) return false;
  try {
    if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // fallback below
  }
  try {
    if (typeof document === "undefined") return false;
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.cssText = "position:fixed;opacity:0";
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    ta.remove();
    return ok;
  } catch {
    return false;
  }
}

export class HttpTransport implements Transport {
  readonly mode = "http" as const;
  constructor(private readonly baseUrl = "") {}

  async getBootstrap(): Promise<BootstrapPayload> {
    try {
      return await requestJson<BootstrapPayload>(`${this.baseUrl}/api/bootstrap`);
    } catch (err) {
      if ((err as { status?: number }).status === 404) {
        const [nodes, status, quota] = await Promise.all([this.getNodes(), this.getStatus(), this.getQuotaGuard()]);
        return { ok: true, nodes, status, quota };
      }
      throw err;
    }
  }

  async getNodes(): Promise<NodeRecord[]> {
    const data = await requestJson<unknown>(`${this.baseUrl}/api/nodes`);
    return Array.isArray(data) ? (data as NodeRecord[]) : [];
  }

  async getStatus(): Promise<StatusSnapshot> {
    return requestJson<StatusSnapshot>(`${this.baseUrl}/api/status.json`).catch((e: { status?: number }) => {
      if (e.status === 404) return { ok: false, service_active: false };
      throw e;
    });
  }

  async getQuotaGuard(): Promise<QuotaGuardSummary> {
    return requestJson<QuotaGuardSummary>(`${this.baseUrl}/api/quota/guard`).catch((e: { status?: number }) => {
      if (e.status === 404) return { ok: false, usage_fresh: false, guards: [] };
      throw e;
    });
  }

  async probePorts(host: string, sshPort = 22): Promise<PortProbeResult[]> {
    return host.trim() ? defaultPortProbePlan(sshPort) : [];
  }

  async parsePaste(raw: string): Promise<ParsedServerInput> {
    return parseServerInput(raw);
  }

  subscribeEvents(onEvent: (ev: OwnlineEvent) => void): () => void {
    if (typeof EventSource === "undefined") return () => {};
    const es = new EventSource(`${this.baseUrl}/api/events`);
    es.addEventListener("ready", (e) => {
      try { onEvent({ type: "ready", payload: JSON.parse((e as MessageEvent).data || "{}") }); }
      catch { onEvent({ type: "ready", payload: {} }); }
    });
    es.onerror = () => onEvent({ type: "error", payload: { readyState: es.readyState } });
    return () => es.close();
  }
}

export class WailsTransport implements Transport {
  readonly mode = "wails" as const;
  constructor(private readonly bridge: WailsBridge) {}

  async getBootstrap(): Promise<BootstrapPayload> {
    const [nodes, status, quota] = await Promise.all([this.getNodes(), this.getStatus(), this.getQuotaGuard()]);
    return { ok: true, nodes, status, quota };
  }
  getNodes = async () => (await this.bridge.go?.main?.App?.GetNodes?.()) ?? [];
  getStatus = async () => (await this.bridge.go?.main?.App?.GetStatus?.()) ?? { ok: true, service_active: false };
  getQuotaGuard = async () => (await this.bridge.go?.main?.App?.GetQuotaGuard?.()) ?? { ok: false, usage_fresh: false, guards: [] };
  probePorts = async (host: string, sshPort = 22) => (await this.bridge.go?.main?.App?.ProbePorts?.(host, sshPort)) ?? defaultPortProbePlan(sshPort);
  parsePaste = async (raw: string) => (await this.bridge.go?.main?.App?.ParsePaste?.(raw)) ?? parseServerInput(raw);
  subscribeEvents(onEvent: (ev: OwnlineEvent) => void): () => void {
    return this.bridge.runtime?.EventsOn?.("ownline:event", (data) => onEvent({ type: String(data.type || "event"), payload: data })) || (() => {});
  }
}

export function createTransport(): Transport {
  if (typeof window !== "undefined") {
    const w = window as unknown as WailsBridge;
    if (w.go?.main?.App) {
      return new WailsTransport(w);
    }
  }
  return new HttpTransport();
}
