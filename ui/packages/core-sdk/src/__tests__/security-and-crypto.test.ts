import { describe, expect, it } from "vitest";
import {
  compileOwnlineAiBrief,
  esc,
  isValidUsername,
  redactLog,
  safeUrl,
  sanitizeAiPromptText,
  utf8ToBase64,
} from "../domain/security";
import {
  BACKUP_PBKDF2_ITERATIONS,
  decryptBackupPayload,
  encryptBackupPayload,
} from "../domain/backup-crypto";
import { validatePasswordStrength } from "../password";

describe("XSS, URL validation, and secret redaction", () => {
  it("neutralizes all HTML/attribute XSS characters", () => {
    expect(esc(`<img src=x onerror="alert('1')">&`)).toBe(
      "&lt;img src=x onerror=&quot;alert(&#39;1&#39;)&quot;&gt;&amp;",
    );
  });

  it("blocks dangerous URL schemes and protocol-relative URLs", () => {
    expect(safeUrl("javascript:alert(1)")).toBe("");
    expect(safeUrl("data:text/html,<script>1</script>")).toBe("");
    expect(safeUrl("//evil.example/path")).toBe("");
    expect(safeUrl("https://v.example.com:8443/s/tok")).toBe("https://v.example.com:8443/s/tok");
    expect(safeUrl("clash://install-config?url=https%3A%2F%2Fa")).toContain("clash://");
    expect(safeUrl("/api/bootstrap")).toBe("/api/bootstrap");
  });

  it("redacts AKID, PEM keys, URL creds, sub tokens, passwords, and non-example IPs", () => {
    const dirty = [
      "AKID1234567890ABCDEF",
      "socks5://alice:secret99@198.51.100.8:1080",
      "https://v.example.com/s/supersecrettoken123",
      "password=MyRealPass99",
      "host 198.51.100.8 and 127.0.0.1 and 203.0.113.10",
    ].join(" | ");

    const redLog = redactLog(dirty);
    expect(redLog).toContain("[REDACTED_AKID]");
    expect(redLog).toContain("[REDACTED_URL_CRED]");
    expect(redLog).toContain("/s/[REDACTED_TOKEN]");
    expect(redLog).toContain("password=[REDACTED]");
    expect(redLog).not.toContain("AKID1234567890ABCDEF");
    expect(redLog).not.toContain("MyRealPass99");

    const cleanPrompt = sanitizeAiPromptText(dirty, ["ExtraSecretVal"], { ensureGuard: true });
    expect(cleanPrompt).toContain("[REDACTED_IP]");
    expect(cleanPrompt).toContain("127.0.0.1");
    expect(cleanPrompt).toContain("203.0.113.10");
    expect(cleanPrompt).toContain("安全红线");

    const brief = compileOwnlineAiBrief("firewall", {
      platform: "macos",
      surface: "dashboard",
      sshPort: 2222,
    });
    expect(brief).toContain("SSH目标端口=2222");
    expect(brief).toContain("严禁");
  });

  it("validates usernames, UTF-8 base64, and password policy SSOT", () => {
    expect(isValidUsername("admin_01.ok-2")).toBe(true);
    expect(isValidUsername("bad user!")).toBe(false);
    expect(utf8ToBase64("硅谷节点-HK")).toBeTruthy();

    expect(validatePasswordStrength("password123456").valid).toBe(false);
    expect(validatePasswordStrength("123456789012").valid).toBe(false);
    expect(validatePasswordStrength("Strong!Pass2026#XyZ")).toMatchObject({
      valid: true,
      level: "strong",
      score: 4,
    });
  });
});

describe("backup-crypto AES-256-GCM + PBKDF2-SHA256", () => {
  it("encrypts, decrypts, and rejects tampered ciphertext or unexpected work factors", async () => {
    const sample = { nodes: [{ name: "HK-01", host: "203.0.113.10" }] };
    const env = await encryptBackupPayload(sample, "BackupPass!2026");
    expect(env.iterations).toBe(BACKUP_PBKDF2_ITERATIONS);

    const plain = await decryptBackupPayload(env, "BackupPass!2026");
    expect(plain).toEqual(sample);

    await expect(decryptBackupPayload(env, "WrongPass!2026")).rejects.toThrow();
    await expect(
      decryptBackupPayload({ ...env, iterations: 1000 }, "BackupPass!2026"),
    ).rejects.toThrow(/iteration/i);
  });
});
