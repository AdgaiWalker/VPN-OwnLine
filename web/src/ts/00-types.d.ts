/* Shared TypeScript domain declarations for Evergreen OwnLine web frontend. */

interface OwnlineNode {
  name: string;
  host: string;
  port?: number;
  role?: "exit" | "relay" | "standalone" | string;
  type?: "vless" | "hysteria2" | string;
  enabled?: boolean;
  health?: string;
  cleanup_pending?: boolean;
  landing_policy?: string;
  isp_proxy?: Record<string, any> | null;
  [key: string]: any;
}

interface OwnlineBackupEnvelope {
  format: "ownline-node-backup";
  version: number;
  kdf: "PBKDF2-SHA256";
  iterations: number;
  cipher: "AES-256-GCM";
  salt: string;
  iv: string;
  ciphertext: string;
}

interface OwnlineBackupCryptoAPI {
  encrypt(data: unknown, password: string): Promise<OwnlineBackupEnvelope>;
  decrypt(data: OwnlineBackupEnvelope, password: string): Promise<any>;
}

interface OwnlineSetupInput {
  host: string;
  port: number;
  username: string;
  auth_type: string;
  secret?: string;
  [key: string]: any;
}

interface OwnlineQuotaGuardItem {
  ip?: string;
  name?: string;
  used_gb?: number | null;
  total_gb?: number | null;
  percent?: number | null;
  status?: string;
  stale?: boolean;
  paused?: boolean;
  reset_day?: number | string | null;
  [key: string]: any;
}

type I18nDict = Record<string, Record<string, string>>;

interface Window {
  OwnlineBackupCrypto?: OwnlineBackupCryptoAPI;
  OwnlineSetupInput?: Record<string, any>;
  [key: string]: any;
}

interface Element {
  value?: any;
  disabled?: boolean;
  checked?: boolean;
  open?: boolean;
  placeholder?: string;
  required?: boolean;
  elements?: any;
  offsetWidth?: number;
  files?: FileList | null;
  selectedIndex?: number;
  options?: HTMLOptionsCollection;
  src?: string;
  href?: string;
  target?: string;
  rel?: string;
  download?: string;
  type?: string;
  onclick?: any;
  onchange?: any;
  oninput?: any;
  onsubmit?: any;
  dataset?: DOMStringMap;
  style?: CSSStyleDeclaration;
  showModal?: () => void;
  close?: (returnValue?: string) => void;
  hidePopover?: () => void;
  focus?: (options?: FocusOptions) => void;
  select?: () => void;
  click?: () => void;
  reset?: () => void;
}

interface EventTarget {
  tagName?: string;
  open?: boolean;
  value?: any;
  dataset?: DOMStringMap;
  closest?: (selector: string) => any;
  getAttribute?: (name: string) => string | null;
  removeAttribute?: (name: string) => void;
}

interface Event {
  key?: string;
  _fromPrimary?: boolean;
}

interface Error {
  data?: any;
}

interface PerformanceEntry {
  hadRecentInput?: boolean;
  value?: number;
}

declare var OwnlineBackupCrypto: OwnlineBackupCryptoAPI | undefined;
declare var OwnlineSetupInput: Record<string, any> | undefined;
declare var QRCode: any;
declare var renderQuota: ((...args: any[]) => any) | undefined;
declare var ownlineProbeLocalPing: ((...args: any[]) => any) | undefined;
