import { parseServerInput } from "./paste";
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

export class HttpTransport implements Transport {
  readonly mode = "http" as const;

  constructor(private readonly baseUrl = "") {}

  async getBootstrap(): Promise<BootstrapPayload> {
    const res = await fetch(`${this.baseUrl}/api/bootstrap`, {
      credentials: "same-origin",
      cache: "no-store",
    });
    if (res.status === 404) {
      const [nodes, status, quota] = await Promise.all([
        this.getNodes(),
        this.getStatus(),
        this.getQuotaGuard(),
      ]);
      return { ok: true, nodes, status, quota };
    }
    if (!res.ok) {
      const data = await parseJsonResponse<{ error?: string }>(res).catch((err) => {
        throw err;
      });
      throw new Error(data.error || `HTTP ${res.status}`);
    }
    return parseJsonResponse<BootstrapPayload>(res);
  }

  async getNodes(): Promise<NodeRecord[]> {
    const res = await fetch(`${this.baseUrl}/api/nodes`, { credentials: "same-origin" });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const data = await parseJsonResponse<unknown>(res);
    return Array.isArray(data) ? (data as NodeRecord[]) : [];
  }

  async getStatus(): Promise<StatusSnapshot> {
    const res = await fetch(`${this.baseUrl}/api/status.json`, { credentials: "same-origin" });
    if (res.status === 404) {
      return { ok: false, service_active: false };
    }
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return parseJsonResponse<StatusSnapshot>(res);
  }

  async getQuotaGuard(): Promise<QuotaGuardSummary> {
    const res = await fetch(`${this.baseUrl}/api/quota/guard`, { credentials: "same-origin" });
    if (res.status === 404) {
      return { ok: false, usage_fresh: false, guards: [] };
    }
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return parseJsonResponse<QuotaGuardSummary>(res);
  }

  async probePorts(host: string, sshPort = 22): Promise<PortProbeResult[]> {
    if (!host.trim()) {
      return [];
    }
    return defaultPortProbePlan(sshPort);
  }

  async parsePaste(raw: string): Promise<ParsedServerInput> {
    return parseServerInput(raw);
  }

  subscribeEvents(onEvent: (ev: OwnlineEvent) => void): () => void {
    if (typeof EventSource === "undefined") return () => {};
    const es = new EventSource(`${this.baseUrl}/api/events`);
    es.addEventListener("ready", (e) => {
      try {
        onEvent({ type: "ready", payload: JSON.parse((e as MessageEvent).data || "{}") });
      } catch {
        onEvent({ type: "ready", payload: {} });
      }
    });
    es.onerror = () => {
      onEvent({ type: "error", payload: { readyState: es.readyState } });
    };
    return () => es.close();
  }
}

export class WailsTransport implements Transport {
  readonly mode = "wails" as const;

  constructor(private readonly bridge: WailsBridge) {}

  async getBootstrap(): Promise<BootstrapPayload> {
    const [nodes, status, quota] = await Promise.all([
      this.getNodes(),
      this.getStatus(),
      this.getQuotaGuard(),
    ]);
    return { ok: true, nodes, status, quota };
  }

  async getNodes(): Promise<NodeRecord[]> {
    if (this.bridge.go?.main?.App?.GetNodes) {
      return this.bridge.go.main.App.GetNodes();
    }
    return [];
  }

  async getStatus(): Promise<StatusSnapshot> {
    if (this.bridge.go?.main?.App?.GetStatus) {
      return this.bridge.go.main.App.GetStatus();
    }
    return { ok: true, service_active: false };
  }

  async getQuotaGuard(): Promise<QuotaGuardSummary> {
    if (this.bridge.go?.main?.App?.GetQuotaGuard) {
      return this.bridge.go.main.App.GetQuotaGuard();
    }
    return { ok: false, usage_fresh: false, guards: [] };
  }

  async probePorts(host: string, sshPort = 22): Promise<PortProbeResult[]> {
    if (this.bridge.go?.main?.App?.ProbePorts) {
      return this.bridge.go.main.App.ProbePorts(host, sshPort);
    }
    return defaultPortProbePlan(sshPort);
  }

  async parsePaste(raw: string): Promise<ParsedServerInput> {
    if (this.bridge.go?.main?.App?.ParsePaste) {
      return this.bridge.go.main.App.ParsePaste(raw);
    }
    return parseServerInput(raw);
  }

  subscribeEvents(onEvent: (ev: OwnlineEvent) => void): () => void {
    const unsub = this.bridge.runtime?.EventsOn?.("ownline:event", (data) => {
      onEvent({ type: String(data.type || "event"), payload: data });
    });
    return unsub || (() => {});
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
