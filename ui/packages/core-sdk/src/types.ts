export type CloudProviderId = "oracle" | "tencent" | "aliyun" | "generic";

export interface ErrorSpec {
  title: string;
  cause: string;
  uncertain: boolean;
  steps: string[];
  cloud_hints: Record<CloudProviderId, string>;
}

export interface ErrorCatalog {
  schema_version: number;
  updated_at: string;
  errors: Record<string, ErrorSpec>;
}

export interface ParsedServerInput {
  host: string;
  port: number;
  username: string;
  auth_type: "password" | "private_key" | "";
  has_secret: boolean;
}

export interface PortProbeResult {
  port: number;
  proto: "tcp" | "udp";
  status: "open" | "blocked" | "uncertain";
  error_code?: string;
  latency_ms: number;
}

export interface InstallProgress {
  stage: string;
  percent: number;
  message: string;
  done: boolean;
}

export interface NodeRecord {
  name: string;
  host: string;
  port: number;
  role: "exit" | "relay" | "standalone";
  type: "vless" | "hysteria2";
  health?: string;
  enabled: boolean;
  cleanup_pending?: boolean;
}

export interface StatusSnapshot {
  ok?: boolean;
  generated_at?: string;
  updated_at?: string;
  service_active?: boolean;
  nodes?: NodeRecord[];
  [key: string]: unknown;
}

export interface QuotaGuardItem {
  ip: string;
  name: string;
  used_gb?: number | null;
  total_gb?: number | null;
  percent?: number | null;
  status: string;
  stale?: boolean;
  source?: string;
  control_supported?: boolean;
  paused?: boolean;
  reset_day?: number | string | null;
}

export interface QuotaGuardSummary {
  ok?: boolean;
  watermarks?: {
    warning: number;
    tripped: number;
  };
  usage_fresh?: boolean;
  guards?: QuotaGuardItem[];
  [key: string]: unknown;
}

export interface OwnlineEvent {
  type: string;
  payload: Record<string, unknown>;
}

export interface Transport {
  readonly mode: "wails" | "http";
  getNodes(): Promise<NodeRecord[]>;
  getStatus(): Promise<StatusSnapshot>;
  getQuotaGuard(): Promise<QuotaGuardSummary>;
  probePorts(host: string, sshPort?: number): Promise<PortProbeResult[]>;
  parsePaste(raw: string): Promise<ParsedServerInput>;
  subscribeEvents(onEvent: (ev: OwnlineEvent) => void): () => void;
}
