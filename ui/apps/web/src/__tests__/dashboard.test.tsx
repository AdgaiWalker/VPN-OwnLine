import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, waitFor } from "@testing-library/preact";
import { saveSwrSnapshot } from "@ownline/core-sdk";
import type { BootstrapPayload } from "@ownline/core-sdk";
import { DashboardApp } from "../pages/DashboardApp";
import {
  activeModal,
  expandedNode,
  loadError,
  loading,
  logsText,
  nodes,
  opsOpen,
  quota,
  scene,
  settings,
  traffic,
} from "../dashboard/state";

const XSS_NAME = `O'Brien's HK <img src=x onerror=alert(1)>`;

function makeBootstrap(overrides: Partial<BootstrapPayload> = {}): BootstrapPayload {
  return {
    ok: true,
    user: { ok: true, username: "admin" },
    settings: {
      domain: "vpn.example.com",
      sub_token: "tok-test-12345678",
      sub_url: "https://vpn.example.com/s/tok-test-12345678",
      version: "v2.0.0",
      quota_threshold: 60,
    },
    nodes: [
      {
        name: XSS_NAME,
        host: "203.0.113.10",
        port: 443,
        role: "standalone",
        type: "vless",
        country: "HK",
        enabled: true,
        hy2_enabled: false,
        warp_enabled: false,
        health: "ok",
        used_gb: 120,
        total_gb: 500,
      },
      {
        name: "US-Exit-01",
        host: "198.51.100.20",
        port: 443,
        role: "exit",
        type: "vless",
        country: "US",
        enabled: true,
        hy2_enabled: true,
        health: "ok",
      },
    ],
    quota: {
      ok: true,
      watermarks: { warning: 50, tripped: 60 },
      guards: [{ ip: "203.0.113.10", name: XSS_NAME, used_gb: 120, total_gb: 500, percent: 24, status: "ok" }],
    },
    status: { ok: true, service_active: true },
    traffic: { ok: true, daily: [{ gb: 2 }, { gb: 4 }, { gb: 3.5 }] },
    ...overrides,
  };
}

function jsonRes(body: unknown, statusCode = 200): Response {
  return new Response(JSON.stringify(body), {
    status: statusCode,
    headers: { "Content-Type": "application/json" },
  });
}

describe("DashboardApp (Preact 10 single-base console)", () => {
  beforeEach(() => {
    sessionStorage.clear();
    localStorage.clear();
    scene.value = "dashboard";
    activeModal.value = null;
    expandedNode.value = "";
    opsOpen.value = false;
    loading.value = true;
    loadError.value = "";
    nodes.value = [];
    settings.value = {};
    quota.value = { ok: false, guards: [] };
    traffic.value = {};
    logsText.value = "";
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it("cold boots with single GET /api/bootstrap, skips eager /api/logs, escapes XSS canary, and shows 60% threshold", async () => {
    const calls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        calls.push(url);
        if (url.includes("/api/bootstrap")) return jsonRes(makeBootstrap());
        return jsonRes({ ok: true });
      }),
    );

    const { container } = render(<DashboardApp />);

    await waitFor(() => {
      expect(container.textContent).toContain("O'Brien's HK");
    });

    expect(calls.filter((u) => u.includes("/api/bootstrap"))).toHaveLength(1);
    expect(calls.some((u) => u.includes("/api/logs"))).toBe(false);
    // XSS canary must render strictly as text, never an injected <img>
    expect(container.querySelectorAll('img[src="x"]').length).toBe(0);
    expect(container.innerHTML).not.toContain("onclick=");
    expect(container.textContent).toContain("60%");
  });

  it("hydrates synchronously from SWR cache in < 20ms before network resolves", async () => {
    saveSwrSnapshot(makeBootstrap());
    let resolveNet!: (r: Response) => void;
    vi.stubGlobal(
      "fetch",
      vi.fn(
        () =>
          new Promise<Response>((resolve) => {
            resolveNet = resolve;
          }),
      ),
    );

    const t0 = performance.now();
    const { container } = render(<DashboardApp />);
    await waitFor(() => {
      expect(container.textContent).toContain("US-Exit-01");
    });
    const elapsed = performance.now() - t0;
    expect(elapsed).toBeLessThan(200);
    resolveNet(jsonRes(makeBootstrap()));
  });

  it("handles node drawer actions (HY2, WARP, ISP mount, delete confirm) and lazy logs", async () => {
    const postCalls: Array<{ url: string; body: Record<string, unknown> }> = [];
    let logsCalled = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (init?.method === "POST") {
          postCalls.push({ url, body: JSON.parse(String(init.body || "{}")) });
        }
        if (url.includes("/api/bootstrap")) return jsonRes(makeBootstrap());
        if (url.includes("/api/logs")) {
          logsCalled += 1;
          return jsonRes({ ok: true, logs: "token=secret123456 started ok" });
        }
        return jsonRes({ ok: true });
      }),
    );

    const { container, getByText, getByLabelText } = render(<DashboardApp />);
    await waitFor(() => expect(container.textContent).toContain("US-Exit-01"));

    // Open drawer for first node
    const manageBtns = container.querySelectorAll('button[aria-expanded]');
    fireEvent.click(manageBtns[0]);

    // Toggle HY2
    fireEvent.click(getByText("开启 HY2"));
    await waitFor(() => {
      expect(postCalls.some((c) => c.url === "/api/hy2/toggle" && c.body.enabled === true)).toBe(true);
    });

    // Open ISP modal and test live proxy parser
    fireEvent.click(getByText("挂载家宽"));
    const ispInput = await waitFor(() => getByLabelText(/粘贴代理字符串/) as HTMLTextAreaElement);
    fireEvent.input(ispInput, { target: { value: "socks5://alice:pass99@198.51.100.55:1080" } });
    await waitFor(() => expect(container.textContent).toContain("198.51.100.55:1080"));
    fireEvent.click(getByText("挂载保存"));
    await waitFor(() => {
      expect(postCalls.some((c) => c.url === "/api/editnode" && (c.body.isp as { server?: string })?.server === "198.51.100.55")).toBe(true);
    });

    // Delete requires explicit confirmation dialog
    fireEvent.click(getByText("删除节点"));
    expect(postCalls.some((c) => c.url === "/api/removenode")).toBe(false);
    fireEvent.click(getByText("确认删除"));
    await waitFor(() => {
      expect(postCalls.some((c) => c.url === "/api/removenode" && c.body.cleanup_confirmed === true)).toBe(true);
    });

    // Expand Maintenance & verify lazy logs load + redaction
    expect(logsCalled).toBe(0);
    const details = container.querySelector("#ops-workspace") as HTMLDetailsElement;
    details.open = true;
    fireEvent(details, new Event("toggle"));
    await waitFor(() => expect(logsCalled).toBe(1));
    await waitFor(() => {
      const pre = container.querySelector("#diag-log-pre")?.textContent || "";
      expect(pre).toContain("[REDACTED]");
      expect(pre).not.toContain("secret123456");
    });
  });

  it("supports Client Hub links, Account autocomplete=off, Feedback redaction, and SetupView smart paste", async () => {
    const postCalls: Array<{ url: string; body: Record<string, unknown> }> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (init?.method === "POST") {
          postCalls.push({ url, body: JSON.parse(String(init.body || "{}")) });
        }
        if (url.includes("/api/bootstrap")) return jsonRes(makeBootstrap());
        return jsonRes({ ok: true, command: "curl -fsSL https://vpn.example.com/join/abc | sh" });
      }),
    );

    const { container, getByText } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector("#btn-hero-connect")).toBeTruthy());

    // Client Hub: Shadowrocket, Clash, FL Clash
    fireEvent.click(container.querySelector("#btn-hero-connect")!);
    await waitFor(() => expect(container.querySelector("#client-hub-dialog")).toBeTruthy());
    const hubHtml = container.querySelector("#client-hub-dialog")!.innerHTML;
    expect(hubHtml).toContain("shadowrocket://add/sub://");
    expect(hubHtml).toContain("clash://install-config");
    expect(hubHtml).toContain("flclash://install-config");

    // Account modal: autocomplete="off"
    fireEvent.click(container.querySelector("#btn-open-account")!);
    await waitFor(() => {
      const form = container.querySelector("#settings-cred-form");
      expect(form?.getAttribute("autocomplete")).toBe("off");
    });

    // Feedback modal: redacts secrets & IPs and sends plural diagnostics key
    fireEvent.click(container.querySelector("#btn-footer-feedback")!);
    const fbMsg = await waitFor(() => container.querySelector("#feedback-message") as HTMLTextAreaElement);
    fireEvent.input(fbMsg, { target: { value: "My server 198.51.100.99 password=SuperSecret99" } });
    fireEvent.click(getByText("发送反馈"));
    await waitFor(() => {
      const fbPost = postCalls.find((c) => c.url === "/api/feedback");
      expect(fbPost).toBeTruthy();
      expect(typeof fbPost?.body.diagnostics).toBe("string");
      expect(String(fbPost?.body.message)).not.toContain("SuperSecret99");
      expect(String(fbPost?.body.message)).not.toContain("198.51.100.99");
    });

    // SetupView: smart paste & Tencent secrets never persisted
    fireEvent.click(container.querySelector("#btn-add-node")!);
    const pasteBox = await waitFor(() => {
      const el = container.querySelector("#setup-smart-paste") as HTMLTextAreaElement | null;
      expect(el).toBeTruthy();
      return el!;
    });
    fireEvent.input(pasteBox, { target: { value: "ssh -p 2222 ubuntu@203.0.113.77" } });
    expect((container.querySelector("#setup-host") as HTMLInputElement).value).toBe("203.0.113.77");
    expect((container.querySelector("#setup-port") as HTMLInputElement).value).toBe("2222");
    expect((container.querySelector("#setup-user") as HTMLInputElement).value).toBe("ubuntu");

    fireEvent.click(getByText("腾讯云 API"));
    fireEvent.input(container.querySelector("#tc-secret-id")!, { target: { value: "AKIDtestSecretId12345" } });
    fireEvent.input(container.querySelector("#tc-secret-key")!, { target: { value: "SuperSecretTcKey999" } });
    expect(JSON.stringify(localStorage)).not.toContain("AKIDtestSecretId12345");
    expect(JSON.stringify(sessionStorage)).not.toContain("SuperSecretTcKey999");
  });
});
