import { parseServerInput } from "./paste";
import type {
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

export class HttpTransport implements Transport {
  readonly mode = "http" as const;

  constructor(private readonly baseUrl = "") {}

  async getNodes(): Promise<NodeRecord[]> {
    const res = await fetch(`${this.baseUrl}/api/nodes`, { credentials: "same-origin" });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const data = (await res.json()) as unknown;
    return Array.isArray(data) ? (data as NodeRecord[]) : [];
  }

  async getStatus(): Promise<StatusSnapshot> {
    const res = await fetch(`${this.baseUrl}/api/status.json`, { credentials: "same-origin" });
    if (res.status === 404) {
      return { ok: false, service_active: false };
    }
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return (await res.json()) as StatusSnapshot;
  }

  async getQuotaGuard(): Promise<QuotaGuardSummary> {
    const res = await fetch(`${this.baseUrl}/api/quota/guard`, { credentials: "same-origin" });
    if (res.status === 404) {
      return { ok: false, usage_fresh: false, guards: [] };
    }
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return (await res.json()) as QuotaGuardSummary;
  }

  async probePorts(host: string, sshPort = 22): Promise<PortProbeResult[]> {
    if (!host.trim()) {
      return [];
    }
    // Browser HTTP transport cannot perform raw TCP/UDP probes directly; return conservative uncertain statuses.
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
    return { ok: false, usage_fresh: false, watermarks: { warning: 75, tripped: 85 }, guards: [] };
  }

  async probePorts(host: string, sshPort = 22): Promise<PortProbeResult[]> {
    if (!host.trim()) {
      return [];
    }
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
    if (this.bridge.runtime?.EventsOn) {
      return this.bridge.runtime.EventsOn("ownline:event", (payload) => {
        onEvent({ type: "ownline:event", payload });
      });
    }
    return () => {};
  }
}

export function createTransport(baseUrl = ""): Transport {
  const w = (typeof window !== "undefined" ? (window as unknown as WailsBridge) : {}) as WailsBridge;
  if (w.go?.main?.App) {
    return new WailsTransport(w);
  }
  return new HttpTransport(baseUrl);
}
