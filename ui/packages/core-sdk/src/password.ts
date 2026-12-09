import policyData from "./generated/password-policy.json";

interface PasswordPolicyContract {
  schema_version: number;
  min_length: number;
  min_variety_under_16: number;
  weak_prefixes: string[];
  blocklist: string[];
}

const policy = policyData as PasswordPolicyContract;

export const MIN_PASSWORD_LENGTH = policy.min_length || 12;
const MIN_VARIETY_UNDER_16 = policy.min_variety_under_16 || 2;
const WEAK_PASSWORD_BLOCKLIST = new Set<string>(policy.blocklist.map((w) => w.toLowerCase()));
const WEAK_PREFIX_RE = new RegExp(
  `^(?:${policy.weak_prefixes.map((p) => p.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|")})[0-9!@#$%^&*._-]*$`,
  "i",
);
const REPEATED_CHAR_RE = /^(.)\1+$/;

export type PasswordStrengthLevel = "empty" | "weak" | "fair" | "strong";

export interface PasswordStrengthResult {
  valid: boolean;
  level: PasswordStrengthLevel;
  score: number;
  lengthOk: boolean;
  notCommon: boolean;
  hasUpper: boolean;
  hasLower: boolean;
  hasDigit: boolean;
  hasSymbol: boolean;
  errorCode?: "ERR_WEAK_PASSWORD";
  reason?: string;
}

function isMonotonicSequence(lower: string): boolean {
  if (lower.length < 6) return false;
  let asc = true;
  let desc = true;
  for (let i = 1; i < lower.length; i += 1) {
    const diff = lower.charCodeAt(i) - lower.charCodeAt(i - 1);
    if (diff !== 1) asc = false;
    if (diff !== -1) desc = false;
  }
  return asc || desc;
}

export function validatePasswordStrength(password: string): PasswordStrengthResult {
  const value = password || "";
  if (!value) {
    return {
      valid: false,
      level: "empty",
      score: 0,
      lengthOk: false,
      notCommon: true,
      hasUpper: false,
      hasLower: false,
      hasDigit: false,
      hasSymbol: false,
      errorCode: "ERR_WEAK_PASSWORD",
      reason: `请输入至少 ${MIN_PASSWORD_LENGTH} 位管理面板密码`,
    };
  }

  const trimmed = value.trim();
  const lower = trimmed.toLowerCase();
  const lengthOk = trimmed.length > 0 && value.length >= MIN_PASSWORD_LENGTH;
  const notCommon =
    !WEAK_PASSWORD_BLOCKLIST.has(lower) &&
    !WEAK_PREFIX_RE.test(lower) &&
    !REPEATED_CHAR_RE.test(value) &&
    !isMonotonicSequence(lower);

  const hasUpper = /[A-Z]/.test(value);
  const hasLower = /[a-z]/.test(value);
  const hasDigit = /\d/.test(value);
  const hasSymbol = /[^A-Za-z0-9]/.test(value);
  const classes = [hasUpper, hasLower, hasDigit, hasSymbol].filter(Boolean).length;
  const varietyOk = value.length >= 16 || classes >= MIN_VARIETY_UNDER_16;

  const valid = lengthOk && notCommon && varietyOk;
  if (!valid) {
    const reason = !lengthOk
      ? `密码长度不足（当前 ${value.length} 位，至少需要 ${MIN_PASSWORD_LENGTH} 位）`
      : !notCommon
        ? "密码过于常见或规律过于简单，请更换更高强度的组合"
        : "16 位以下密码至少需要包含 2 种字符类型（如字母与数字）";
    return {
      valid: false,
      level: "weak",
      score: lengthOk ? 1 : 0,
      lengthOk,
      notCommon,
      hasUpper,
      hasLower,
      hasDigit,
      hasSymbol,
      errorCode: "ERR_WEAK_PASSWORD",
      reason,
    };
  }

  const strong = classes >= 3 || value.length >= 16;
  const score = classes >= 3 && value.length >= 16 ? 4 : strong ? 3 : 2;
  const level: PasswordStrengthLevel = strong ? "strong" : "fair";
  return {
    valid: true,
    level,
    score,
    lengthOk,
    notCommon,
    hasUpper,
    hasLower,
    hasDigit,
    hasSymbol,
  };
}

const UPPER = "ABCDEFGHJKLMNPQRSTUVWXYZ";
const LOWER = "abcdefghijkmnopqrstuvwxyz";
const DIGITS = "23456789";
const SYMBOLS = "-_@#%+";
const ALL_CHARS = UPPER + LOWER + DIGITS + SYMBOLS;

function secureRandomInt(maxExclusive: number): number {
  if (typeof globalThis.crypto === "undefined" || typeof globalThis.crypto.getRandomValues !== "function") {
    throw new Error("Secure CSPRNG (crypto.getRandomValues) is required to generate passwords");
  }
  const limit = 256 - (256 % maxExclusive);
  const buf = new Uint8Array(1);
  while (true) {
    globalThis.crypto.getRandomValues(buf);
    if (buf[0] < limit) {
      return buf[0] % maxExclusive;
    }
  }
}

export function generateStrongPassword(length = 16): string {
  const targetLen = Math.max(length, MIN_PASSWORD_LENGTH);
  const chars: string[] = [
    UPPER[secureRandomInt(UPPER.length)],
    LOWER[secureRandomInt(LOWER.length)],
    DIGITS[secureRandomInt(DIGITS.length)],
    SYMBOLS[secureRandomInt(SYMBOLS.length)],
  ];
  for (let i = 4; i < targetLen; i += 1) {
    chars.push(ALL_CHARS[secureRandomInt(ALL_CHARS.length)]);
  }
  for (let i = chars.length - 1; i > 0; i -= 1) {
    const j = secureRandomInt(i + 1);
    const tmp = chars[i];
    chars[i] = chars[j];
    chars[j] = tmp;
  }
  return chars.join("");
}
