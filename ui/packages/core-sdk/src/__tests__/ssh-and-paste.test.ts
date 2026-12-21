import { describe, expect, it } from "vitest";
import {
  hasSSHPrivateKeyHeader,
  isSSHPrivateKeyEncrypted,
  parseSSHAddressSpec,
  parseServerBundle,
} from "../domain/ssh";

describe("parseSSHAddressSpec", () => {
  it("parses ssh command, user, IPv4, IPv6, and custom ports", () => {
    expect(parseSSHAddressSpec("ssh -p 2222 ubuntu@203.0.113.10")).toEqual({
      host: "203.0.113.10",
      username: "ubuntu",
      port: 2222,
      explicitUser: true,
      explicitPort: true,
      validPort: true,
      normalized: "ubuntu@203.0.113.10:2222",
    });

    expect(parseSSHAddressSpec("https://203.0.113.10:8443/dashboard")).toMatchObject({
      host: "203.0.113.10",
      port: 8443,
      validPort: true,
    });

    expect(parseSSHAddressSpec("[2001:db8::1]:2200")).toMatchObject({
      host: "2001:db8::1",
      port: 2200,
      validPort: true,
      normalized: "[2001:db8::1]:2200",
    });

    expect(parseSSHAddressSpec("203.0.113.10:99999").validPort).toBe(false);
    expect(parseSSHAddressSpec("203.0.113.10:abc").validPort).toBe(false);
    expect(parseSSHAddressSpec("203.0.113.10：2222")).toMatchObject({
      host: "203.0.113.10",
      port: 2222,
      validPort: true,
    });
  });

  it("preserves host, user, and port across property sweep", () => {
    const hosts = ["203.0.113.10", "vps.example.com", "198.51.100.4"];
    const users = ["root", "ubuntu", "debian", "ops_user"];
    const ports = [22, 2222, 65535];
    for (const h of hosts) {
      for (const u of users) {
        for (const p of ports) {
          const raw = `ssh -p ${p} ${u}@${h}`;
          const parsed = parseSSHAddressSpec(raw);
          expect(parsed.host).toBe(h);
          expect(parsed.username).toBe(u);
          expect(parsed.port).toBe(p);
          expect(parsed.validPort).toBe(true);
        }
      }
    }
  });
});

describe("parseServerBundle & PEM key detection", () => {
  it("extracts public IP over private IP, ignores masked passwords, and detects bundles", () => {
    const raw = [
      "内网IP: 10.0.0.12",
      "公网IP: 203.0.113.45",
      "用户名: ubuntu",
      "端口: 22022",
      "初始密码: ******",
    ].join("\n");
    const res = parseServerBundle(raw);
    expect(res.host).toBe("203.0.113.45");
    expect(res.username).toBe("ubuntu");
    expect(res.port).toBe(22022);
    expect(res.password).toBe("");
    expect(res.isBundle).toBe(true);
  });

  it("extracts PEM private keys and distinguishes encrypted vs unencrypted keys", () => {
    const plainOpenSsh =
      "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQ==\n-----END OPENSSH PRIVATE KEY-----";
    const encOpenSsh =
      "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAACmFlczI1Ni1jdHI=\n-----END OPENSSH PRIVATE KEY-----";
    const encPkcs8 =
      "-----BEGIN ENCRYPTED PRIVATE KEY-----\nMIIFDjBABgkqhkiG9w0BBQ0wMzAbBgkqhkiG9w0BBQwwDgQI\n-----END ENCRYPTED PRIVATE KEY-----";

    expect(hasSSHPrivateKeyHeader(plainOpenSsh)).toBe(true);
    expect(hasSSHPrivateKeyHeader(plainOpenSsh.replace(/\n/g, "\r\n"))).toBe(true);
    expect(hasSSHPrivateKeyHeader(plainOpenSsh.replace(/\n/g, ""))).toBe(false);
    expect(isSSHPrivateKeyEncrypted(plainOpenSsh)).toBe(false);
    expect(isSSHPrivateKeyEncrypted(encOpenSsh)).toBe(true);
    expect(isSSHPrivateKeyEncrypted(encPkcs8)).toBe(true);

    const bundle = parseServerBundle(`Host: 198.51.100.7\n${plainOpenSsh}`);
    expect(bundle.host).toBe("198.51.100.7");
    expect(bundle.privateKey).toContain("BEGIN OPENSSH PRIVATE KEY");
    expect(bundle.isBundle).toBe(true);
  });
});
