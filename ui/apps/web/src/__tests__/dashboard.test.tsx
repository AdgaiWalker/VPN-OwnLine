import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, waitFor } from "@testing-library/preact";
import { hydrate } from "preact";
import { APP_VERSION, saveSwrSnapshot } from "../sdk";
import type { BootstrapPayload } from "../sdk";
import { Topbar } from "../dashboard/Topbar";
import { DashboardApp } from "../pages/DashboardApp";
import {
  installTask,
  resetDashboardState,
  trackInstallJob,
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
    resetDashboardState();
  });

  afterEach(() => {
    cleanup();
    resetDashboardState();
    vi.unstubAllGlobals();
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

  it("hydrates from SWR cache before network resolves", async () => {
    saveSwrSnapshot(makeBootstrap());
    let resolveNet!: (r: Response) => void;
    let netResolved = false;
    vi.stubGlobal(
      "fetch",
      vi.fn(
        () =>
          new Promise<Response>((resolve) => {
            resolveNet = (r: Response) => {
              netResolved = true;
              resolve(r);
            };
          }),
      ),
    );

    const t0 = performance.now();
    const { container } = render(<DashboardApp />);
    await waitFor(() => {
      expect(container.textContent).toContain("US-Exit-01");
    });
    const elapsed = performance.now() - t0;
    expect(netResolved).toBe(false);
    expect(elapsed).toBeLessThan(2000);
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
          return jsonRes({
            ok: true,
            logs: [{ ts: "2026-12-18 12:00:00", level: "INFO", src: "SYSTEM", msg: "token=secret123456 started ok" }],
          });
        }
        return jsonRes({ ok: true });
      }),
    );

    const { container, getByText, getByLabelText } = render(<DashboardApp />);
    await waitFor(() => expect(container.textContent).toContain("US-Exit-01"), { timeout: 4000 });

    // Open drawer for first node
    const manageBtns = container.querySelectorAll("#nodes-list button[aria-expanded]");
    fireEvent.click(manageBtns[0]);

    // Toggle HY2
    fireEvent.click(getByText("开启 HY2"));
    await waitFor(() => {
      expect(postCalls.some((c) => c.url === "/api/hy2/toggle" && c.body.enabled === true)).toBe(true);
    });

    // Open ISP modal and test live proxy parser
    fireEvent.click(getByText("挂载家宽"));
    const ispInput = await waitFor(() => getByLabelText(/粘贴代理字符串/) as HTMLTextAreaElement, { timeout: 4000 });
    fireEvent.input(ispInput, { target: { value: "socks5://alice:pass99@198.51.100.55:1080" } });
    await waitFor(() => expect(container.textContent).toContain("198.51.100.55:1080"), { timeout: 4000 });
    fireEvent.click(getByText("挂载保存"));
    await waitFor(() => {
      expect(
        postCalls.some(
          (c) =>
            c.url === "/api/editnode" &&
            (c.body.isp as { server?: string; ai_only?: boolean })?.server === "198.51.100.55" &&
            (c.body.isp as { server?: string; ai_only?: boolean })?.ai_only === true,
        ),
      ).toBe(true);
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
    await waitFor(() => expect(logsCalled).toBe(1), { timeout: 4000 });
    await waitFor(() => {
      const pre = container.querySelector("#diag-log-pre")?.textContent || "";
      expect(pre).toContain("[REDACTED]");
      expect(pre).not.toContain("secret123456");
    });

    // Ops layout: threshold carries a % suffix instead of a duplicated label value; guide shows a chevron
    expect(container.querySelector("#quota-form .input-suffix #quota-threshold-input")).toBeTruthy();
    expect(container.querySelector("#quota-form label")?.textContent).not.toMatch(/\d+%/);
    expect(container.querySelector(".ops-inline #btn-backup-export")).toBeTruthy();
    expect(container.querySelector("#panel-onboarding-guide summary .ops-guide-chevron")).toBeTruthy();

    // Test minimal log filter controls & diagnostic summary pack copy
    const fetchMock = globalThis.fetch as ReturnType<typeof vi.fn>;
    const warnBtn = container.querySelector("#diag-log-level-warn") as HTMLButtonElement;
    fireEvent.click(warnBtn);
    await waitFor(() => expect(fetchMock.mock.calls.some(([u]) => String(u).includes("/api/logs?level=WARN%2CERROR"))).toBe(true));

    const srcSelect = container.querySelector("#diag-log-src-filter") as HTMLSelectElement;
    fireEvent.change(srcSelect, { target: { value: "AGENT" } });
    await waitFor(() => expect(fetchMock.mock.calls.some(([u]) => String(u).includes("src=AGENT"))).toBe(true));

    let copiedText = "";
    const origExec = document.execCommand;
    const clipSpy = typeof navigator.clipboard?.writeText === "function"
      ? vi.spyOn(navigator.clipboard, "writeText").mockImplementation(async (t: string) => {
          copiedText = t;
        })
      : null;
    document.execCommand = vi.fn(() => {
      const tas = document.querySelectorAll("textarea");
      copiedText = tas.length > 0 ? tas[tas.length - 1].value : "";
      return true;
    });
    try {
      fireEvent.click(getByText("复制脱敏日志"));
      await waitFor(() => expect(copiedText).toContain("Evergreen Diagnostics |"));
      expect(copiedText).toContain("filter=WARN,ERROR/AGENT");
      expect(copiedText).not.toContain("secret123456");
    } finally {
      clipSpy?.mockRestore();
      document.execCommand = origExec;
    }
  });

  it("confirms a HY2 toggle that actually landed when restarting sing-box drops the response", async () => {
    let hy2On = false;
    let toggles = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.includes("/api/hy2/toggle")) {
          toggles += 1;
          hy2On = Boolean(JSON.parse(String(init?.body || "{}")).enabled);
          throw new TypeError("Failed to fetch");
        }
        if (url.includes("/api/bootstrap")) {
          const b = makeBootstrap();
          b.nodes = b.nodes?.map((n) => (n.name === XSS_NAME ? { ...n, hy2_enabled: hy2On } : n));
          return jsonRes(b);
        }
        return jsonRes({ ok: true });
      }),
    );

    const { container, getByText } = render(<DashboardApp />);
    await waitFor(() => expect(container.textContent).toContain("US-Exit-01"), { timeout: 4000 });
    fireEvent.click(container.querySelectorAll("#nodes-list button[aria-expanded]")[0]);
    fireEvent.click(getByText("开启 HY2"));
    await waitFor(
      () => {
        expect(toggles).toBe(1);
        expect(container.textContent).toContain("HY2 已开启（连接重建后已确认）");
      },
      { timeout: 5000 },
    );
    expect(container.textContent).not.toContain("HY2 切换失败");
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
    await waitFor(() => expect(container.querySelector("#btn-hero-connect")).toBeTruthy(), { timeout: 4000 });

    // Client Hub: Shadowrocket, Clash, FL Clash + masked subscription URL by default
    fireEvent.click(container.querySelector("#btn-hero-connect")!);
    await waitFor(() => expect(container.querySelector("#client-hub-dialog")).toBeTruthy(), { timeout: 4000 });
    const hubEl = container.querySelector("#client-hub-dialog")!;
    const hubHtml = hubEl.innerHTML;
    expect(hubHtml).toContain("shadowrocket://add/sub://");
    expect(hubHtml).toContain("clash://install-config");
    expect(hubHtml).toContain("flclash://install-config");
    expect(hubEl.textContent).toContain("/s/••••••••");
    expect(hubEl.textContent).not.toContain("tok-test-12345678");
    expect(hubEl.querySelector(".copy-box.is-masked")).toBeTruthy();
    expect(hubEl.querySelectorAll(".client-links a.btn img.client-icon")).toHaveLength(3);
    fireEvent.click(getByText("显示"));
    await waitFor(() => expect(hubEl.textContent).toContain("tok-test-12345678"), { timeout: 4000 });
    expect(hubEl.querySelector(".copy-box.is-masked")).toBeNull();

    // Account modal: browser autofill cannot silently rename the account
    fireEvent.click(container.querySelector("#btn-open-account")!);
    await waitFor(() => {
      const form = container.querySelector("#settings-cred-form");
      expect(form?.getAttribute("autocomplete")).toBe("off");
    });
    const credForm = container.querySelector("#settings-cred-form")!;
    expect(credForm.querySelector("#settings-username")).toBeNull();
    expect(credForm.querySelector('input[name="username"]')).toBeNull();
    const loginInput = credForm.querySelector("#settings-new-login") as HTMLInputElement;
    expect(loginInput.readOnly).toBe(true);
    expect(loginInput.getAttribute("autocomplete")).toBe("off");
    const fieldIds = Array.from(credForm.querySelectorAll("input")).map((el) => el.id).filter(Boolean);
    expect(fieldIds.indexOf("settings-new-login")).toBeGreaterThan(fieldIds.indexOf("settings-confirm-pass"));
    fireEvent.focus(loginInput);
    await waitFor(() => expect(loginInput.readOnly).toBe(false));

    // Feedback modal via overflow menu: redacts secrets & IPs and sends plural diagnostics key
    fireEvent.click(container.querySelector("#btn-topbar-more")!);
    fireEvent.click(container.querySelector("#btn-footer-feedback")!);
    expect(container.querySelector("#btn-topbar-more")?.getAttribute("aria-expanded")).toBe("false");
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
    }, { timeout: 4000 });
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

  it("polls upgrade status to completion and shows active residential ISP before switching", async () => {
    let statusCalls = 0;
    const boot = makeBootstrap();
    boot.nodes![0].isp = { type: "socks", server: "168.158.185.30", server_port: 6297, username: "olduser" };

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.includes("/api/bootstrap")) return jsonRes(boot);
        if (url.includes("/api/system/check_update")) {
          return jsonRes({ ok: true, has_update: true, latest_version: "v1.3.0", changelog: "fix isp sync" });
        }
        if (url.includes("/api/system/upgrade-status")) {
          statusCalls += 1;
          return jsonRes({ ok: true, status: "succeeded", version: "v1.3.0" });
        }
        if (url.includes("/api/system/upgrade")) {
          return jsonRes({ ok: true, job_id: "abc123" });
        }
        return jsonRes({ ok: true });
      }),
    );

    const { container, getByText } = render(<DashboardApp />);
    await waitFor(() => expect(container.textContent).toContain("US-Exit-01"), { timeout: 4000 });

    // Verify IspBody shows currently mounted residential IP
    const manageBtns = container.querySelectorAll("#nodes-list button[aria-expanded]");
    fireEvent.click(manageBtns[0]);
    fireEvent.click(getByText("切换住宅 IP"));
    await waitFor(() => expect(container.textContent).toContain("当前已挂载：SOCKS · 168.158.185.30:6297"), { timeout: 4000 });

    // Verify SettingsBody upgrade flow polls /api/system/upgrade-status via overflow menu
    fireEvent.click(container.querySelector("#btn-topbar-more")!);
    fireEvent.click(container.querySelector('button[aria-label="偏好设置"]')!);
    expect(container.querySelector("#btn-topbar-more")?.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(await waitFor(() => container.querySelector("#btn-check-update")!));
    const upBtn = await waitFor(() => getByText("立即更新到 v1.3.0"));
    fireEvent.click(upBtn);
    await waitFor(() => expect(statusCalls).toBeGreaterThanOrEqual(1), { timeout: 2500 });
    await waitFor(() => expect(container.textContent).toContain("升级完成 (v1.3.0)"), { timeout: 4000 });
  });

  it("renders the traffic usage balance sheet with progress, remaining and per-server rows", async () => {
    const boot = makeBootstrap();
    boot.quota.guards = [
      ...(boot.quota.guards || []),
      { ip: "198.51.100.20", name: "US-Exit-01", used_gb: 200, total_gb: 500, percent: 40, status: "normal" },
    ];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).includes("/api/bootstrap")) return jsonRes(boot);
        return jsonRes({ ok: true });
      }),
    );
    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector("#quota-summary-banner")).toBeTruthy(), { timeout: 4000 });
    const usage = container.querySelector("#quota-summary-banner")!;
    expect(usage.textContent).toContain("流量使用状况");
    expect(usage.textContent).toContain("320.0");
    expect(usage.textContent).toContain("/ 1000 GB");
    expect(usage.textContent).toContain("32.0%");
    expect(usage.textContent).toContain("剩余");
    expect(usage.textContent).toContain("680.0 GB");
    expect(usage.textContent).toContain("按服务器分布");
    expect(usage.querySelectorAll(".usage-row")).toHaveLength(2);
    expect(usage.querySelector(".usage-row-name")?.textContent).toContain("O'Brien's HK");
    expect(usage.querySelector('[role="progressbar"]')?.getAttribute("aria-valuenow")).toBe("32");
    expect(usage.querySelectorAll(".usage-ruler .usage-tick")).toHaveLength(41);
    expect(usage.querySelector(".heat-svg")).toBeTruthy();
    expect(usage.querySelectorAll(".heat-month").length).toBeGreaterThan(8);
    // Batched SVG paths keep the grid at <=5 DOM nodes instead of 364 cells.
    expect(usage.querySelectorAll(".heat-level").length).toBeGreaterThan(0);
    expect(usage.querySelectorAll(".heat-level").length).toBeLessThanOrEqual(5);
    expect(usage.querySelector(".heat-detail")?.textContent).toContain("日均");
    expect(usage.querySelector(".heat-level-4")).toBeTruthy();
  });

  it("keeps hero actions merged into connect plus subscription and groups topbar utilities", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).includes("/api/bootstrap")) return jsonRes(makeBootstrap());
        return jsonRes({ ok: true });
      }),
    );
    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector("#btn-hero-connect")).toBeTruthy(), { timeout: 4000 });

    const heroButtons = container.querySelectorAll("#client-ready-box button");
    expect(heroButtons).toHaveLength(2);
    expect(container.querySelector("#btn-hero-qr")?.textContent).toContain("订阅");

    fireEvent.click(container.querySelector("#btn-hero-qr")!);
    await waitFor(() => expect(container.querySelector("#qr-dialog #btn-copy-sub")).toBeTruthy(), { timeout: 4000 });
    expect(container.querySelector("#qr-dialog")?.textContent).toContain("订阅与二维码");
    const genericSubscription = container.querySelector("#qr-dialog .legacy-sub summary")!;
    fireEvent.click(genericSubscription);
    await waitFor(() => expect(container.querySelector("#qr-dialog .legacy-sub img")?.getAttribute("src")).toBe("/api/qr?url=https%3A%2F%2Fvpn.example.com%2Fs%2Ftok-test-12345678"));

    expect(container.querySelector(".brand-title")?.textContent).toBe("长青");
    expect(container.querySelector(".topbar-group")).toBeNull();
    const moreBtn = container.querySelector("#btn-topbar-more") as HTMLButtonElement;
    expect(moreBtn).toBeTruthy();
    expect(moreBtn.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(moreBtn);
    await waitFor(() => expect(moreBtn.getAttribute("aria-expanded")).toBe("true"));
    const moreMenu = container.querySelector("#topbar-more-menu")!;
    expect(moreMenu.getAttribute("data-ux-single-stroke")).toBe("true");
    expect(moreMenu.querySelectorAll("button, a")).toHaveLength(5);
    expect(moreMenu.textContent).toContain("偏好设置与更新");
    expect(moreMenu.textContent).toContain("反馈与诊断");
    expect(moreMenu.textContent).toContain("GitHub 开源仓库");
    const authorMenuLink = moreMenu.querySelector("#btn-topbar-author") as HTMLAnchorElement;
    expect(authorMenuLink?.getAttribute("href")).toBe("https://www.iwalk.pro/");
    expect(authorMenuLink?.getAttribute("rel")).toBe("noopener noreferrer");
    expect(authorMenuLink?.textContent).toContain("Walker · iwalk.pro");
    expect(moreMenu.querySelector("#btn-topbar-studio")).toBeNull();
    const goodloopMenuLink = moreMenu.querySelector("#btn-topbar-goodloop") as HTMLAnchorElement;
    expect(goodloopMenuLink?.getAttribute("href")).toBe("https://goodloop.si/");
    expect(goodloopMenuLink?.getAttribute("rel")).toBe("noopener noreferrer");
    const footerAuthorLink = container.querySelector("#footer-author-link") as HTMLAnchorElement;
    expect(footerAuthorLink?.getAttribute("href")).toBe("https://www.iwalk.pro/");
    expect(footerAuthorLink?.getAttribute("rel")).toBe("noopener noreferrer");
    expect(footerAuthorLink?.textContent).toBe("Walker · Dora");
    expect(container.querySelector("#footer-studio-link")).toBeNull();
    const footerGoodloopLink = container.querySelector("#footer-goodloop-link") as HTMLAnchorElement;
    expect(footerGoodloopLink?.getAttribute("href")).toBe("https://goodloop.si/");
    expect(footerGoodloopLink?.getAttribute("rel")).toBe("noopener noreferrer");
    fireEvent.keyDown(document, { key: "Escape" });
    await waitFor(() => expect(moreBtn.getAttribute("aria-expanded")).toBe("false"));
  });

  it("folds companion HY2 into one server card and honors real Go wire contracts for ping, verify, repair, reconcile, and node jobs", async () => {
    const postCalls: Array<{ url: string; body: Record<string, unknown> }> = [];
    const svBoot = makeBootstrap({
      nodes: [
        {
          name: "硅谷",
          host: "43.153.56.137",
          exit_ip: "168.158.185.30",
          port: 443,
          role: "exit",
          type: "vless",
          enabled: true,
          hy2_enabled: true,
          local: true,
          health: "ok",
          isp: { type: "socks", server: "168.158.185.30", server_port: 6297, username: "u" },
        },
        {
          name: "硅谷-HY2",
          host: "43.153.56.137",
          exit_ip: "168.158.185.30",
          port: 443,
          role: "exit",
          type: "hysteria2",
          enabled: true,
          local: true,
          health: "ok",
        },
      ],
      status: { _ts: "2026-12-18T00:00:00Z", 硅谷: { ok: true, ms: 15 } },
      quota: {
        ok: true,
        watermarks: { warning: 80, tripped: 90 },
        guards: [{ ip: "43.153.56.137", name: "硅谷", used_gb: 176.7, total_gb: 512, percent: 34.5, status: "normal" }],
      },
    });

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (init?.method === "POST") {
          postCalls.push({ url, body: JSON.parse(String(init.body || "{}")) });
        }
        if (url.includes("/api/bootstrap")) return jsonRes(svBoot);
        if (url.includes("/api/ping")) return jsonRes({ ok: true, status: { _ts: "now", 硅谷: { ok: true, ms: 9 } } });
        if (url.includes("/api/verify")) return jsonRes({ ok: true, result: { health: "ok", detail: "tcp reachable", ms: 9 } });
        if (url.includes("/api/repair")) return jsonRes({ ok: true, all_ok: true, results: [{ name: "硅谷", ok: true }] });
        if (url.includes("/api/quota/reconcile")) return jsonRes({ ok: true, panel_gb: 176.7, official_gb: 180, diff_gb: 3.3 });
        if (url.includes("/api/logs")) return jsonRes({ ok: true, logs: [{ ts: "2026-12-18 12:00:00", level: "INFO", msg: "ok" }] });
        if (url.includes("/api/node/job")) return jsonRes({ ok: true, state: "done", step: 5, stepname: "部署完成" });
        return jsonRes({ ok: true });
      }),
    );

    const { container, getByText, queryByText } = render(<DashboardApp />);
    await waitFor(() => expect(container.textContent).toContain("硅谷"), { timeout: 4000 });

    // Only 1 server card rendered (HY2 folded), auto-pair hidden, exit IP + quota + latency shown
    expect(container.querySelectorAll("article.node-row")).toHaveLength(1);
    expect(queryByText("自动配对中转")).toBeNull();
    expect(container.textContent).toContain("1 台服务器");
    expect(container.textContent).toContain("出口 168.158.185.30");
    expect(container.textContent).toContain("176.7/512 GB");
    expect(container.textContent).toContain("15 ms");

    // Ping refresh updates latency from Go status map
    fireEvent.click(getByText("测速刷新"));
    await waitFor(() => expect(container.textContent).toContain("9 ms"), { timeout: 4000 });

    // Per-node check calls /api/verify with { name: "硅谷" } (NOT /api/node/check)
    fireEvent.click(container.querySelector("#nodes-list button[aria-expanded]")!);
    fireEvent.click(getByText("节点体检"));
    await waitFor(() => {
      expect(postCalls.some((c) => c.url === "/api/verify" && c.body.name === "硅谷")).toBe(true);
    });
    expect(postCalls.some((c) => c.url === "/api/node/check")).toBe(false);

    // Maintenance verify, repair, and bill reconcile all send required Go contract payloads
    const details = container.querySelector("#ops-workspace") as HTMLDetailsElement;
    details.open = true;
    fireEvent(details, new Event("toggle"));

    fireEvent.click(getByText("修复重载"));
    await waitFor(() => {
      expect(postCalls.some((c) => c.url === "/api/repair" && c.body.name === "硅谷")).toBe(true);
    });

    const reconcileGb = container.querySelector("#reconcile-official-gb") as HTMLInputElement;
    fireEvent.input(reconcileGb, { target: { value: "180" } });
    fireEvent.input(container.querySelector("#reconcile-reset-day")!, { target: { value: "15" } });
    fireEvent.submit(reconcileGb.closest("form")!);
    await waitFor(() => {
      expect(
        postCalls.some(
          (c) => c.url === "/api/quota/reconcile" && c.body.official_gb === 180 && c.body.official_reset_day === 15,
        ),
      ).toBe(true);
    });
    await waitFor(() => expect(container.textContent).toContain("差值 +3.3 GB"), { timeout: 4000 });

    // Node install job polling honors Go state + stepname
    trackInstallJob("job-1", "部署测试", true);
    await waitFor(() => {
      expect(installTask.value?.done).toBe(true);
      expect(installTask.value?.message).toBe("部署完成");
    });
  });

  it("hides WARP on remote nodes and hides relay controls when no relay node exists", async () => {
    const dualExitBoot = makeBootstrap({
      nodes: [
        { name: "Local-Exit", host: "43.153.56.137", port: 443, role: "exit", type: "vless", enabled: true, local: true, health: "ok" },
        { name: "Remote-Exit", host: "198.51.100.22", port: 443, role: "exit", type: "vless", enabled: true, local: false, health: "ok" },
      ],
      status: { _ts: "now", "Local-Exit": { ok: true, ms: 12 }, "Remote-Exit": { ok: true, ms: 48 } },
    });

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).includes("/api/bootstrap")) return jsonRes(dualExitBoot);
        return jsonRes({ ok: true });
      }),
    );

    const { container, queryByText } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelectorAll("article.node-row")).toHaveLength(2));
    expect(queryByText("自动配对中转")).toBeNull();

    const manageBtns = container.querySelectorAll("#nodes-list button[aria-expanded]");
    // Local node drawer shows 开启 WARP and 计费设置, hides 中转路由
    fireEvent.click(manageBtns[0]);
    const localDrawer = container.querySelector("#nodes-list .node-drawer")!;
    expect(localDrawer.textContent).toContain("开启 WARP");
    expect(localDrawer.textContent).toContain("计费设置");
    expect(localDrawer.textContent).not.toContain("中转路由");

    // Remote node drawer hides 开启 WARP and 中转路由, shows 计费设置
    fireEvent.click(manageBtns[1]);
    const remoteDrawer = container.querySelector("#nodes-list .node-drawer")!;
    expect(remoteDrawer.textContent).not.toContain("开启 WARP");
    expect(remoteDrawer.textContent).not.toContain("中转路由");
    expect(remoteDrawer.textContent).toContain("计费设置");
  });

  it("hydrates SSR Topbar without stale hidden attribute and attaches native popover", async () => {
    const proto = HTMLElement.prototype as unknown as Record<string, unknown>;
    const origShow = proto.showPopover;
    const origHide = proto.hidePopover;
    const hadShow = Object.prototype.hasOwnProperty.call(proto, "showPopover");
    const hadHide = Object.prototype.hasOwnProperty.call(proto, "hidePopover");
    proto.showPopover = () => {};
    proto.hidePopover = () => {};

    const root = document.createElement("div");
    root.innerHTML =
      '<header class="topbar">' +
      '<a class="brand" href="#" aria-label="长青"><span class="brand-title">长青</span></a>' +
      '<div class="topbar-actions">' +
      '<button class="pill-preview" id="status-pill" type="button"><span id="status-dot" class="status-dot"></span><span id="status-text">连接中...</span></button>' +
      '<div class="topbar-more-wrap">' +
      '<button class="topbar-more-btn" id="btn-topbar-more" type="button" aria-label="更多选项" aria-controls="topbar-more-menu" aria-expanded="false" title="设置、反馈与仓库"></button>' +
      '<div id="topbar-more-menu" class="topbar-more-menu" data-ux-single-stroke="true" hidden>' +
      '<button class="topbar-menu-item" id="btn-footer-settings" type="button">偏好设置与更新</button>' +
      '<button class="topbar-menu-item" id="btn-footer-feedback" type="button">反馈与诊断</button>' +
      '<hr class="topbar-menu-sep" aria-hidden="true" />' +
      '<a class="topbar-menu-item" id="btn-topbar-github" href="https://github.com/AdgaiWalker/VPN-OwnLine" target="_blank" rel="noopener noreferrer">GitHub 开源仓库</a>' +
      '<a class="topbar-menu-item" id="btn-topbar-author" href="https://www.iwalk.pro/" target="_blank" rel="noopener noreferrer">Walker · iwalk.pro</a>' +
      '<a class="topbar-menu-item" id="btn-topbar-goodloop" href="https://goodloop.si/" target="_blank" rel="noopener noreferrer">Goodloop · goodloop.si</a>' +
      "</div></div>" +
      '<button class="user-pill-btn" id="btn-open-account" type="button"><span class="user-avatar" id="topbar-user-avatar">A</span><span id="topbar-user-name">admin</span></button>' +
      "</div></header>";
    document.body.appendChild(root);

    try {
      expect(root.querySelector("#topbar-more-menu")?.hasAttribute("hidden")).toBe(true);
      expect(root.querySelector("#topbar-more-menu")?.getAttribute("popover")).toBeNull();

      hydrate(<Topbar />, root);

      await waitFor(() => {
        const menu = root.querySelector("#topbar-more-menu")!;
        const btn = root.querySelector("#btn-topbar-more")!;
        expect(menu.getAttribute("popover")).toBe("auto");
        expect(menu.hasAttribute("hidden")).toBe(false);
        expect(btn.getAttribute("popovertarget")).toBe("topbar-more-menu");
      });

      const menu = root.querySelector("#topbar-more-menu")!;
      const btn = root.querySelector("#btn-topbar-more")!;
      const openEvt = new Event("toggle");
      Object.defineProperty(openEvt, "newState", { value: "open" });
      menu.dispatchEvent(openEvt);
      await waitFor(() => expect(btn.getAttribute("aria-expanded")).toBe("true"));

      const closeEvt = new Event("toggle");
      Object.defineProperty(closeEvt, "newState", { value: "closed" });
      menu.dispatchEvent(closeEvt);
      await waitFor(() => expect(btn.getAttribute("aria-expanded")).toBe("false"));
    } finally {
      root.remove();
      if (hadShow) proto.showPopover = origShow;
      else delete proto.showPopover;
      if (hadHide) proto.hidePopover = origHide;
      else delete proto.hidePopover;
    }
  });

  it("handles stateful ISP ai_only toggle, pending remote apply, abort-on-unmount diagnostics, and SWR secret scrubbing", async () => {
    sessionStorage.setItem("ownline_swr_v1", JSON.stringify({ legacy: true }));
    const postCalls: Array<{ url: string; body: Record<string, unknown> }> = [];
    let diagSignal: AbortSignal | undefined;
    let diagStarted = false;
    const boot: {
      ok: boolean;
      user: string;
      settings: Record<string, unknown>;
      nodes: Array<Record<string, unknown>>;
      status: Record<string, unknown>;
      quota: Record<string, unknown>;
    } = {
      ok: true,
      user: "dora",
      settings: { domain: "v.example.com", sub_token: "tok-1", version: APP_VERSION },
      nodes: [
        {
          name: "俄勒冈",
          host: "136.67.3.190",
          port: 443,
          role: "exit",
          type: "vless",
          enabled: true,
          uuid: "11111111-secret",
          password: "must-not-be-cached",
          legacy_extra: "drop-me",
          landing: { host: "198.51.100.88", uuid: "landing-secret-uuid" },
          isp: { type: "socks", server: "168.158.184.163", server_port: 6174, username: "alice", password: "isp-secret", ai_only: false },
          remote_apply: { pending_apply: false, applied_mode: "global", desired_mode: "global" },
        },
      ],
      status: { 俄勒冈: { ok: true, ms: 180 } },
      quota: { ok: true, guards: [] },
    };

    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (init?.method === "POST") {
        const body = init.body ? JSON.parse(String(init.body)) : {};
        postCalls.push({ url, body });
        if (url === "/api/node/diagnose") {
          diagSignal = init.signal ?? undefined;
          diagStarted = true;
          const node = boot.nodes[0];
          const isp = node.isp as { ai_only?: boolean };
          const ra = node.remote_apply as { pending_apply?: boolean } | undefined;
          return new Response(
            JSON.stringify({
              ok: true,
              node: "俄勒冈",
              node_type: "vless",
              host: "136.67.3.190",
              probe_vantage: "master",
              remote_node: true,
              pending_apply: Boolean(ra?.pending_apply),
              scope_note: "All probes execute on the master host.",
              has_isp: true,
              isp_ai_only: Boolean(isp.ai_only),
              isp_udp: false,
              kernel_tuning: { congestion_control: "bbr", qdisc: "fq", rmem_max: 16777216, bbr_active: true, host_scope: "master", is_system_default: true },
              node_tcp: { ok: true, host: "136.67.3.190", port: 443, samples: 3, attempted: 3, succeeded: 3, min_ms: 170, avg_ms: 175, max_ms: 180 },
              direct_egress: { ok: true, vantage: "master", exit_ip: "43.153.56.137", colo: "SJC", cold_ttfb_ms: 150, warm_rtt_ms: 60, warm_ok: true, reused_conn: true, avg_mbps: 120, steady_mbps: 150, bytes: 4000000 },
              isp_egress: { ok: true, vantage: "master", exit_ip: "168.158.184.163", colo: "EWR", cold_ttfb_ms: 2200, warm_rtt_ms: 406, warm_ok: true, reused_conn: true, avg_mbps: 24, steady_mbps: 35, bytes: 4000000 },
              verdict: {
                code: "master_vantage_only",
                severity: "ok",
                summary: "probe ran from master host only; remote VPS egress and kernel were not measured",
              },
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          );
        }
        if (url === "/api/editnode") {
          const isp = boot.nodes[0].isp as { ai_only?: boolean };
          if (typeof body.isp_ai_only === "boolean") {
            isp.ai_only = body.isp_ai_only;
          }
          if (body.retry_apply && body.ssh_private_key) {
            boot.nodes[0].remote_apply = { pending_apply: false, applied_mode: "ai_only", desired_mode: "ai_only" };
            return new Response(JSON.stringify({ ok: true, config_sync: "applied_remote" }), { status: 200, headers: { "Content-Type": "application/json" } });
          }
          boot.nodes[0].remote_apply = { pending_apply: true, pending_reason: "SSH 凭据不在内存中", applied_mode: "global", desired_mode: "ai_only" };
          return new Response(JSON.stringify({ ok: true, config_sync: "remote_manual_required", config_sync_reason: "SSH 凭据不在内存中" }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          });
        }
      }
      if (url.includes("/api/billing")) {
        return new Response(JSON.stringify({ ok: true, hosts: {} }), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify(boot), { status: 200, headers: { "Content-Type": "application/json" } });
    }) as typeof fetch;

    const { container, getByText, getByLabelText } = render(<DashboardApp />);
    await waitFor(() => expect(container.textContent).toContain("住宅 IP · 全局"), { timeout: 4000 });

    // Legacy SWR key removed and v2 cache scrubs credentials.
    expect(sessionStorage.getItem("ownline_swr_v1")).toBeNull();
    const cachedV2 = sessionStorage.getItem("ownline_swr_v2") || "";
    expect(cachedV2).not.toContain("must-not-be-cached");
    expect(cachedV2).not.toContain("isp-secret");
    expect(cachedV2).not.toContain('"username":"alice"');
    expect(cachedV2).not.toContain("11111111-secret");
    expect(cachedV2).not.toContain("landing-secret-uuid");
    expect(cachedV2).not.toContain("legacy_extra");

    fireEvent.click(container.querySelector("#nodes-list button[aria-expanded]")!);
    fireEvent.click(getByText("切换住宅 IP"));
    const toggle = await waitFor(() => getByLabelText(/仅 AI 域名走家宽/) as HTMLInputElement, { timeout: 4000 });
    expect(toggle.checked).toBe(false);
    fireEvent.click(toggle);
    fireEvent.click(getByText("保存分流模式"));
    await waitFor(() => {
      expect(postCalls.some((c) => c.url === "/api/editnode" && c.body.isp_ai_only === true)).toBe(true);
      expect(container.textContent).toContain("配置待应用");
    }, { timeout: 4000 });

    // Open diagnostics: remote vantage warning and pending_apply retry button must appear.
    fireEvent.click(getByText("链路诊断"));
    await waitFor(() => {
      expect(diagStarted).toBe(true);
      expect(container.textContent).toContain("master_vantage_only");
      expect(container.textContent).toContain("远端节点提示");
      expect(container.textContent).toContain("重试应用仅 AI 分流");
    }, { timeout: 4000 });

    // Closing diagnostics aborts in-flight controller.
    const activeSig = diagSignal;
    fireEvent.click(getByText("关闭"));
    expect(activeSig?.aborted).toBe(true);
  });

  it("aborts in-flight diagnostics request on unmount and preserves reopened confirm/ISP modals", async () => {
    let resolveEdit!: (r: Response) => void;
    let resolveDiag!: (r: Response) => void;
    let diagSignal: AbortSignal | undefined;
    let bootstrapCount = 0;
    let resolvePostEditBoot!: (r: Response) => void;
    const boot = {
      ok: true,
      user: "dora",
      settings: { domain: "v.example.com", sub_token: "tok-1", version: APP_VERSION },
      nodes: [
        { name: "node-a", host: "198.51.100.1", port: 443, role: "exit", type: "vless", enabled: true, isp: { type: "socks", server: "198.51.100.90", server_port: 1080, ai_only: false } },
        { name: "node-b", host: "198.51.100.2", port: 443, role: "exit", type: "vless", enabled: true, isp: { type: "socks", server: "198.51.100.91", server_port: 1080, ai_only: false } },
      ],
      status: {},
      quota: { ok: true, guards: [] },
    };
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (init?.method === "POST" && url === "/api/editnode") {
        return new Promise<Response>((resolve) => {
          resolveEdit = resolve;
        });
      }
      if (init?.method === "POST" && url === "/api/node/diagnose") {
        diagSignal = init.signal ?? undefined;
        return new Promise<Response>((resolve) => {
          resolveDiag = resolve;
        });
      }
      if (url.includes("/api/bootstrap")) {
        bootstrapCount += 1;
        if (bootstrapCount === 2) {
          return new Promise<Response>((resolve) => {
            resolvePostEditBoot = resolve;
          });
        }
        return new Response(JSON.stringify(boot), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      if (url.includes("/api/billing")) {
        return new Response(JSON.stringify({ ok: true, hosts: {} }), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify(boot), { status: 200, headers: { "Content-Type": "application/json" } });
    }) as typeof fetch;

    const { container, getByText, getByLabelText } = render(<DashboardApp />);
    await waitFor(() => expect(container.textContent).toContain("node-a"), { timeout: 4000 });

    // 1. In-flight diagnostics must be aborted BEFORE response arrives.
    const expandBtns = container.querySelectorAll("#nodes-list button[aria-expanded]");
    fireEvent.click(expandBtns[0]);
    fireEvent.click(getByText("链路诊断"));
    await waitFor(() => expect(diagSignal).toBeDefined(), { timeout: 4000 });
    expect(diagSignal?.aborted).toBe(false);
    fireEvent.click(getByText("关闭"));
    expect(diagSignal?.aborted).toBe(true);
    resolveDiag(new Response(JSON.stringify({ ok: true }), { status: 200, headers: { "Content-Type": "application/json" } }));

    // 2. Late async callback from node A must not close a reopened ISP modal for node B.
    fireEvent.click(getByText("切换住宅 IP"));
    const toggleA = await waitFor(() => getByLabelText(/仅 AI 域名走家宽/) as HTMLInputElement, { timeout: 4000 });
    fireEvent.click(toggleA);
    fireEvent.click(getByText("保存分流模式"));
    await waitFor(() => expect(resolveEdit).toBeTypeOf("function"), { timeout: 4000 });

    fireEvent.click(getByText("取消"));
    fireEvent.click(container.querySelectorAll("#nodes-list button[aria-expanded]")[1]);
    fireEvent.click(getByText("切换住宅 IP"));
    await waitFor(() => expect(container.querySelector("#isp-dialog-title")?.textContent).toContain("node-b"), { timeout: 4000 });

    resolveEdit(new Response(JSON.stringify({ ok: true, config_sync: "applied_remote" }), { status: 200, headers: { "Content-Type": "application/json" } }));
    await waitFor(() => expect(resolvePostEditBoot).toBeTypeOf("function"), { timeout: 4000 });
    resolvePostEditBoot(new Response(JSON.stringify(boot), { status: 200, headers: { "Content-Type": "application/json" } }));
    await Promise.resolve();
    await Promise.resolve();
    expect(container.querySelector("#isp-dialog-title")?.textContent).toContain("node-b");
  });

  it("does not let a cancelled confirm dialog close a newly opened dialog when its callback finishes", async () => {
    let resolveConfirm!: () => void;
    const boot = {
      ok: true,
      user: "dora",
      settings: { domain: "v.example.com", sub_token: "tok-1", version: APP_VERSION },
      nodes: [{ name: "node-a", host: "198.51.100.1", port: 443, role: "exit", type: "vless", enabled: true }],
      status: {},
      quota: { ok: true, guards: [] },
    };
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("/api/billing")) {
        return new Response(JSON.stringify({ ok: true, hosts: {} }), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify(boot), { status: 200, headers: { "Content-Type": "application/json" } });
    }) as typeof fetch;

    const { activeModal } = await import("../dashboard/state");
    const { container, getByText } = render(<DashboardApp />);
    await waitFor(() => expect(container.textContent).toContain("node-a"), { timeout: 4000 });

    activeModal.value = {
      kind: "confirm",
      title: "旧确认",
      message: "test",
      confirmLabel: "执行旧操作",
      onConfirm: () => new Promise<void>((resolve) => { resolveConfirm = resolve; }),
    };
    const btn = await waitFor(() => getByText("执行旧操作"), { timeout: 4000 });
    fireEvent.click(btn);
    await waitFor(() => expect(resolveConfirm).toBeTypeOf("function"), { timeout: 4000 });

    // User cancels/reopens another modal while the first confirm action is still running.
    activeModal.value = { kind: "settings" };
    await waitFor(() => expect(container.querySelector("#settings-dialog")).toBeTruthy(), { timeout: 4000 });
    resolveConfirm();
    await Promise.resolve();
    await Promise.resolve();
    expect(container.querySelector("#settings-dialog")).toBeTruthy();
  });

  it("renders fleet version sync status in Settings and opens one-time bridge upgrade for legacy agents", async () => {
    const boot = makeBootstrap() as ReturnType<typeof makeBootstrap> & { billing: Record<string, unknown> };
    boot.settings!.version = "v1.6.1";
    boot.billing = {
      ok: true,
      fleet_total: { host_count: 3, online_agents: 2, this_cycle_rx_gb: 0, this_cycle_tx_gb: 0, this_cycle_billed_gb: 0, by_role_billed_gb: {}, mixed_relay_and_exit: false, estimated_cost_by_currency: {} },
      hosts: {
        "198.51.100.1": {
          host: "198.51.100.1", name: "master-sv", role: "exit", local: true, rule_configured: false,
          agent_registered: true, agent_online: true, agent_version: "v1.6.1", agent_upgrade_status: "up_to_date",
          singbox_active: true, quota_paused: false, manual_paused: false, data_source: "tencent",
          rule: { mode: "unlimited" }, status: { state: "ok" },
        },
        "198.51.100.20": {
          host: "198.51.100.20", name: "synced-node", role: "exit", local: false, rule_configured: false,
          agent_registered: true, agent_online: true, agent_version: "v1.6.1", agent_upgrade_status: "up_to_date",
          singbox_active: true, quota_paused: false, manual_paused: false, data_source: "agent",
          rule: { mode: "unlimited" }, status: { state: "ok" },
        },
        "198.51.100.30": {
          host: "198.51.100.30", name: "syncing-node", role: "exit", local: false, rule_configured: false,
          agent_registered: true, agent_online: true, agent_version: "v1.6.0", agent_upgrade_status: "syncing",
          singbox_active: true, quota_paused: false, manual_paused: false, data_source: "agent",
          rule: { mode: "unlimited" }, status: { state: "ok" },
        },
        "198.51.100.40": {
          host: "198.51.100.40", name: "legacy-or", role: "exit", local: false, rule_configured: false,
          agent_registered: true, agent_online: true, agent_version: "v1.5.2", agent_upgrade_status: "manual_upgrade_needed",
          singbox_active: true, quota_paused: false, manual_paused: false, data_source: "agent",
          rule: { mode: "unlimited" }, status: { state: "ok" },
        },
      },
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.includes("/api/bootstrap")) return jsonRes(boot);
        if (url.includes("/api/node/attach-agent")) {
          return jsonRes({ ok: true, command: "curl -fsSL https://v.example.com/join/attach/tok | bash", expires_in: 900 });
        }
        return jsonRes({ ok: true });
      }),
    );

    const { activeModal } = await import("../dashboard/state");
    const { container, getByText } = render(<DashboardApp />);
    await waitFor(() => expect(container.textContent).toContain("US-Exit-01"), { timeout: 4000 });
    activeModal.value = { kind: "settings" };
    await waitFor(() => expect(container.querySelector("#fleet-version-sync")).toBeTruthy(), { timeout: 4000 });
    const syncText = container.querySelector("#fleet-version-sync")?.textContent || "";
    expect(syncText).toContain("节点版本同步（1/3 已同步至 v1.6.1）");
    expect(syncText).toContain("synced-node");
    expect(syncText).toContain("已同步");
    expect(syncText).toContain("syncing-node");
    expect(syncText).toContain("自动同步中...");
    expect(syncText).toContain("legacy-or");
    expect(syncText).toContain("旧版需一次性过桥升级");
    fireEvent.click(getByText("一次性升级"));
    await waitFor(() => expect(container.querySelector("#attach-agent-command")?.textContent).toContain("/join/attach/tok"), { timeout: 4000 });
  });
});
