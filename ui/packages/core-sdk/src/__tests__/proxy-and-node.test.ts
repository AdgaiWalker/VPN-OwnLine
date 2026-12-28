import { describe, expect, it } from "vitest";
import { isValidProxyHost, parseWebshareProxy } from "../domain/proxy";
import { redactLog } from "../domain/security";
import { translate } from "../i18n";
import {
  deriveNodeState,
  extractStatusMap,
  formatLogEntries,
  getQuotaThreshold,
  groupServers,
} from "../domain/node";
import type { NodeRecord } from "../types";

describe("parseWebshareProxy & isValidProxyHost", () => {
  it("parses 4-part, URI, and curl proxy formats", () => {
    expect(parseWebshareProxy("198.51.100.9:8080:usr:p:w:d")).toEqual({
      type: "socks",
      server: "198.51.100.9",
      server_port: 8080,
      username: "usr",
      password: "p:w:d",
    });

    expect(parseWebshareProxy("http://alice:s3cr3t@proxy.example.com:3128")).toEqual({
      type: "http",
      server: "proxy.example.com",
      server_port: 3128,
      username: "alice",
      password: "s3cr3t",
    });

    expect(
      parseWebshareProxy('curl -x "http://198.51.100.2:1080" -U "bob:pass123" https://example.com'),
    ).toEqual({
      type: "http",
      server: "198.51.100.2",
      server_port: 1080,
      username: "bob",
      password: "pass123",
    });
  });

  it("rejects invalid hosts and out-of-range ports", () => {
    expect(isValidProxyHost("999.1.2.3")).toBe(false);
    expect(isValidProxyHost("bad host")).toBe(false);
    expect(isValidProxyHost("203.0.113.1")).toBe(true);
    expect(parseWebshareProxy("203.0.113.1:70000:u:p")).toBeNull();
    expect(parseWebshareProxy("")).toBeNull();
  });
});

describe("deriveNodeState, getQuotaThreshold", () => {
  const nodes: NodeRecord[] = [
    { name: "US-West", host: "43.153.56.137", port: 443, role: "exit", country: "US", type: "vless", enabled: true },
    { name: "SH-Relay", host: "203.0.113.10", port: 443, role: "relay", country: "CN", type: "vless", enabled: true, landing: { host: "43.153.56.137" } },
    { name: "Disabled-Exit", host: "198.51.100.2", port: 443, role: "exit", country: "JP", type: "vless", enabled: false },
    { name: "RJ-Node", host: "198.51.100.3", port: 443, role: "exit", country: "SG", type: "vless", enabled: true, source: "reverse_join" },
  ];

  it("computes HY2 congestion, relay bonding, and reverse_join capability accurately", () => {
    const congested = deriveNodeState(nodes[0], nodes, { "US-West": { ok: true, cn_ok: true, cn_ms: 245 } });
    expect(congested.hasHy2).toBe(true);
    expect(congested.isHy2Active).toBe(false);
    expect(congested.isCongested).toBe(true);
    expect(congested.canRemoteMutate).toBe(true);

    const healthy = deriveNodeState(nodes[0], nodes, { "US-West": { ok: true, cn_ok: true, cn_ms: 80 } });
    expect(healthy.isCongested).toBe(false);

    const relay = deriveNodeState(nodes[1], nodes, {});
    expect(relay.isDomestic).toBe(true);
    expect(relay.isBondedRelay).toBe(true);
    expect(relay.targetText).toBe("US-West");

    const rj = deriveNodeState(nodes[3], nodes, {});
    expect(rj.isReverseJoin).toBe(true);
    expect(rj.canRemoteMutate).toBe(false);

    // Partial capability object without explicit boolean controllable (e.g. legacy { managed, local })
    // must fall back to node source/mode rules instead of erroneously returning false.
    const partialCap = deriveNodeState(
      { ...nodes[0], capability: { managed: true, local: true } },
      nodes,
      {},
    );
    expect(partialCap.canRemoteMutate).toBe(true);

    const explicitFalse = deriveNodeState(
      { ...nodes[0], capability: { managed: true, local: true, controllable: false } },
      nodes,
      {},
    );
    expect(explicitFalse.canRemoteMutate).toBe(false);
  });

  it("evaluates local-TZ expiry dates and unified quota threshold", () => {
    const now = new Date(2026, 11, 15, 12, 0, 0).getTime();
    const soon = deriveNodeState({ ...nodes[0], expire_at: "2026-12-20" }, nodes, {}, {}, true, now);
    expect(soon.expiryKind).toBe("expiring");
    expect(soon.expiryDaysLeft).toBe(6);

    expect(getQuotaThreshold({ watermarks: { warning: 50, tripped: 60 } }, 85)).toBe(60);
    expect(getQuotaThreshold(null, 70)).toBe(70);
    expect(getQuotaThreshold(null, null)).toBe(85);
  });

  it("folds companion HY2 into one ServerView with real status, quota, exit IP, and log formatting", () => {
    const dualProto: NodeRecord[] = [
      {
        name: "硅谷",
        host: "43.153.56.137",
        exit_ip: "168.158.185.30",
        port: 443,
        role: "exit",
        type: "vless",
        enabled: true,
        hy2_enabled: true,
        health: "ok",
        local: true,
        isp: { type: "socks", server: "168.158.184.163", server_port: 6174, username: "u" },
      },
      {
        name: "硅谷-HY2",
        host: "43.153.56.137",
        exit_ip: "168.158.185.30",
        port: 443,
        role: "exit",
        type: "hysteria2",
        enabled: true,
        health: "ok",
        local: true,
      },
    ];
    const st = extractStatusMap({
      _ts: "2026-12-18T00:00:00Z",
      硅谷: { ok: true, ms: 18 },
      "硅谷-HY2": { ok: true, ms: 22 },
    });
    const views = groupServers(dualProto, st, {
      ok: true,
      guards: [{ ip: "43.153.56.137", name: "硅谷", used_gb: 176.7, total_gb: 512, percent: 34.5, status: "normal" }],
    });
    expect(views).toHaveLength(1);
    expect(views[0].primary.name).toBe("硅谷");
    expect(views[0].hy2Node?.name).toBe("硅谷-HY2");
    expect(views[0].protocols).toEqual(["VLESS", "HY2"]);
    expect(views[0].roleLabel).toBe("落地出口");
    expect(views[0].exitIp).toBe("168.158.185.30");
    expect(views[0].latencyMs).toBe(18);
    expect(views[0].quota?.used_gb).toBe(176.7);
    expect(views[0].healthy).toBe(true);

    const unhealthyHy2 = groupServers(
      [dualProto[0], { ...dualProto[1], health: "proxy" }],
      st,
      null,
    );
    expect(unhealthyHy2[0].healthy).toBe(false);
    expect(unhealthyHy2[0].unhealthyReason).toContain("硅谷-HY2");

    expect(
      formatLogEntries({
        logs: [
          { ts: "2026-12-18 12:00:00", level: "INFO", src: "SYSTEM", msg: "started" },
          { ts: "2026-12-18 12:01:00", level: "ERROR", src: "PROBE", msg: "timeout" },
        ],
      }),
    ).toBe("2026-12-18 12:00:00 [INFO] started\n2026-12-18 12:01:00 [ERROR] [PROBE] timeout");
    expect(
      formatLogEntries({
        logs: [
          {
            ts: "2026-12-28T12:00:00Z",
            level: "WARN",
            src: "AGENT",
            event: "heartbeat_auth_failed",
            host: "198.51.100.9",
            msg: "invalid_credentials",
            suppressed: 3,
          },
        ],
      }),
    ).toBe("2026-12-28T12:00:00Z [WARN] [AGENT] heartbeat_auth_failed (198.51.100.9) invalid_credentials (suppressed=3)");
    expect(formatLogEntries({ logs: [] })).toBe("(暂无日志)");
    expect(
      redactLog("GET /join/attach/0123456789abcdef0123456789abcdef Bearer secretBearer123456"),
    ).toBe("GET /join/attach/[REDACTED_TOKEN] Bearer [REDACTED]");
    expect(translate("app_title", "zh")).toBe("长青");
    expect(translate("app_title", "en")).toBe("Evergreen");
  });
});
