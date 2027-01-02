import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, waitFor } from "@testing-library/preact";
import { DashboardApp } from "../pages/DashboardApp";
import { TrafficHeatmap } from "../dashboard/TrafficHeatmap";
import { resetDashboardState } from "../dashboard/state";
import type { BillingPayload, BootstrapWithBilling } from "../dashboard/api";
import { APP_VERSION } from "../sdk";

function jsonRes(body: unknown, statusCode = 200): Response {
  return new Response(JSON.stringify(body), {
    status: statusCode,
    headers: { "Content-Type": "application/json" },
  });
}

function makeMixedBilling(): BillingPayload {
  return {
    ok: true,
    fleet_total: {
      host_count: 3,
      online_agents: 1,
      this_cycle_rx_gb: 95.2,
      this_cycle_tx_gb: 136.4,
      this_cycle_billed_gb: 146.4,
      by_role_billed_gb: { relay: 120.0, exit: 26.4 },
      mixed_relay_and_exit: true,
      estimated_cost_by_currency: { CNY: 30, USD: 1.85 },
    },
    hosts: {
      "203.0.113.10": {
        host: "203.0.113.10",
        name: "CN-Relay-01",
        role: "relay",
        local: true,
        rule_configured: true,
        agent_registered: false,
        agent_online: true,
        singbox_active: true,
        quota_paused: false,
        manual_paused: false,
        data_source: "local_nic",
        rule: {
          mode: "package",
          direction: "tx_only",
          currency: "CNY",
          cycle: { mode: "monthly", reset_day: 15 },
          package_limit_gb: 500,
          monthly_fee: 30,
          balance_anchor: { amount: 0 },
          warn_pct: 75,
          trip_pct: 85,
          auto_pause: true,
          updated_at: "2026-12-20T00:00:00Z",
        },
        status: {
          mode: "package",
          direction: "tx_only",
          currency: "CNY",
          effective_rx_bytes: 80 * 1024 ** 3,
          effective_tx_bytes: 120 * 1024 ** 3,
          billed_bytes: 120 * 1024 ** 3,
          effective_rx_gb: 80,
          effective_tx_gb: 120,
          billed_gb: 120,
          billable_gb: 0,
          limit_gb: 500,
          cycle_cost: 0,
          monthly_fee: 30,
          percent: 24,
          warn_pct: 75,
          trip_pct: 85,
          state: "ok",
          should_pause: false,
          auto_pause: true,
          remaining_allowance_bytes: 305 * 1024 ** 3,
        },
      },
      "198.51.100.20": {
        host: "198.51.100.20",
        name: "US-GCP-Exit",
        role: "exit",
        local: false,
        rule_configured: true,
        agent_registered: true,
        agent_online: false,
        singbox_active: true,
        quota_paused: false,
        manual_paused: false,
        data_source: "agent",
        rule: {
          mode: "prepaid",
          direction: "tx_only",
          currency: "USD",
          cycle: { mode: "monthly", reset_day: 1 },
          balance_anchor: { amount: 10, cost_at_anchor: 0 },
          free_tier_gb: 1,
          unit_price_per_gb: 0.12,
          min_balance_stop: 1,
          monthly_budget_cap: 20,
          auto_pause: true,
          topups: [{ at: "2026-12-01T00:00:00Z", amount: 10, note: "初始充值" }],
          updated_at: "2026-12-20T00:00:00Z",
        },
        status: {
          mode: "prepaid",
          direction: "tx_only",
          currency: "USD",
          effective_rx_bytes: 10.2 * 1024 ** 3,
          effective_tx_bytes: 16.4 * 1024 ** 3,
          billed_bytes: 16.4 * 1024 ** 3,
          effective_rx_gb: 10.2,
          effective_tx_gb: 16.4,
          billed_gb: 16.4,
          billable_gb: 15.4,
          cycle_cost: 1.85,
          remaining_balance: 8.15,
          min_balance_stop: 1,
          monthly_budget_cap: 20,
          percent: 9.3,
          warn_pct: 85,
          trip_pct: 95,
          state: "ok",
          should_pause: false,
          auto_pause: true,
          remaining_allowance_bytes: 59 * 1024 ** 3,
        },
      },
      "192.0.2.30": {
        host: "192.0.2.30",
        name: "JP-Unlimited",
        role: "exit",
        local: false,
        rule_configured: true,
        agent_registered: true,
        agent_online: true,
        singbox_active: false,
        quota_paused: false,
        manual_paused: true,
        data_source: "agent",
        rule: {
          mode: "unlimited",
          direction: "rx_plus_tx",
          currency: "USD",
          cycle: { mode: "manual", reset_day: 1 },
          monthly_fee: 0,
          balance_anchor: { amount: 0 },
          auto_pause: false,
          updated_at: "2026-12-20T00:00:00Z",
        },
        status: {
          mode: "unlimited",
          direction: "rx_plus_tx",
          currency: "USD",
          effective_rx_bytes: 5 * 1024 ** 3,
          effective_tx_bytes: 5 * 1024 ** 3,
          billed_bytes: 10 * 1024 ** 3,
          effective_rx_gb: 5,
          effective_tx_gb: 5,
          billed_gb: 10,
          billable_gb: 0,
          cycle_cost: 0,
          percent: 0,
          warn_pct: 75,
          trip_pct: 85,
          state: "tripped",
          should_pause: true,
          auto_pause: false,
          reason: "manual_pause",
          remaining_allowance_bytes: 0,
        },
      },
    },
  };
}

function makeBillingBootstrap(billingPayload?: BillingPayload | null): BootstrapWithBilling {
  return {
    ok: true,
    user: { ok: true, username: "admin" },
    settings: {
      domain: "vpn.example.com",
      sub_token: "tok-billing-test",
      sub_url: "https://vpn.example.com/s/tok-billing-test",
      version: "v2.0.0",
      quota_threshold: 85,
    },
    nodes: [
      { name: "CN-Relay-01", host: "203.0.113.10", port: 443, role: "relay", type: "vless", enabled: true, local: true, health: "ok" },
      { name: "US-GCP-Exit", host: "198.51.100.20", port: 443, role: "exit", type: "vless", enabled: true, health: "ok" },
      { name: "JP-Unlimited", host: "192.0.2.30", port: 443, role: "exit", type: "vless", enabled: true, health: "ok" },
    ],
    quota: { ok: true, guards: [] },
    status: { ok: true, service_active: true },
    traffic: { ok: true, daily: [{ date: "2026-12-20", gb: 12.5 }], as_of: "2026-12-20" },
    ...(billingPayload !== undefined ? { billing: billingPayload } : {}),
  };
}

describe("Multi-node billing banner and modal (M5-P1-01 / M5-P1-02)", () => {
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

  it("keeps legacy empty state when neither tc.json guards nor billing telemetry exist", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).includes("/api/bootstrap")) return jsonRes(makeBillingBootstrap(undefined));
        return jsonRes({ ok: true });
      }),
    );

    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector("#quota-summary-banner")).toBeTruthy());
    expect(container.textContent).toContain("等待云账单同步");
  });

  it("renders fleet billing summary, multi-currency cost pills, heatmap, mixed-role note, and per-host modes without tc.json", async () => {
    const billingData = makeMixedBilling();
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).includes("/api/bootstrap")) return jsonRes(makeBillingBootstrap(billingData));
        return jsonRes({ ok: true });
      }),
    );

    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector(".billing-fleet-section")).toBeTruthy());

    const banner = container.querySelector("#quota-summary-banner")!;
    expect(banner.textContent).not.toContain("等待云账单同步");
    expect(banner.textContent).toContain("146.4");
    expect(banner.textContent).toContain("CNY 30.00");
    expect(banner.textContent).toContain("USD 1.85");
    expect(banner.textContent).toContain("2/3 台在线");
    expect(banner.textContent).toContain("中转机与落地机两端各自计费");
    expect(banner.querySelector(".usage-hero")?.textContent).not.toMatch(/入\s*[\d.]+\s*\/\s*出\s*[\d.]+\s*GB/);
    const kpiText = banner.querySelector(".usage-kpis")?.textContent || "";
    expect(kpiText).not.toContain("代理在线");
    expect(kpiText).not.toContain("计量覆盖");
    expect(kpiText).not.toContain("计量在线");
    expect(banner.querySelector(".heat-svg")).toBeTruthy();

    const rows = banner.querySelectorAll(".billing-host-row");
    expect(rows).toHaveLength(3);

    const relayRow = banner.querySelector('[data-billing-host="203.0.113.10"]')!;
    expect(relayRow.textContent).toContain("CN-Relay-01");
    expect(relayRow.textContent).toContain("中转");
    expect(relayRow.textContent).toContain("在线");
    expect(relayRow.textContent).toContain("月包");
    expect(relayRow.textContent).toContain("120.0 / 500 GB");
    expect(relayRow.textContent).toContain("24.0%");

    const prepaidRow = banner.querySelector('[data-billing-host="198.51.100.20"]')!;
    expect(prepaidRow.textContent).toContain("US-GCP-Exit");
    expect(prepaidRow.textContent).toContain("出口");
    expect(prepaidRow.textContent).toContain("离线");
    expect(prepaidRow.textContent).toContain("余额按量");
    expect(prepaidRow.textContent).toContain("剩余 $8.15 · 本期 $1.85");

    const unlimRow = banner.querySelector('[data-billing-host="192.0.2.30"]')!;
    expect(unlimRow.textContent).toContain("JP-Unlimited");
    expect(unlimRow.textContent).toContain("不限");
    expect(unlimRow.textContent).toContain("已暂停");
  });

  it("hides cost pills when estimated_cost_by_currency has no positive values", async () => {
    const billingData = makeMixedBilling();
    billingData.fleet_total.estimated_cost_by_currency = { USD: 0 };
    billingData.fleet_total.mixed_relay_and_exit = false;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).includes("/api/bootstrap")) return jsonRes(makeBillingBootstrap(billingData));
        return jsonRes({ ok: true });
      }),
    );

    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector(".billing-fleet-section")).toBeTruthy());
    expect(container.querySelector(".usage-cost-pills")).toBeNull();
    expect(container.querySelector(".usage-mixed-note")).toBeNull();
  });

  it("validates and submits billing rules with progressive mode and cycle disclosure", async () => {
    const postCalls: Array<{ url: string; body: Record<string, unknown> }> = [];
    let billingGets = 0;
    const billingData = makeMixedBilling();

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (init?.method === "POST") {
          postCalls.push({ url, body: JSON.parse(String(init.body || "{}")) });
        }
        if (url.includes("/api/bootstrap")) return jsonRes(makeBillingBootstrap(billingData));
        if (url === "/api/billing") {
          billingGets += 1;
          return jsonRes(billingData);
        }
        return jsonRes({ ok: true });
      }),
    );

    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector('[data-billing-host="203.0.113.10"]')).toBeTruthy());

    fireEvent.click(container.querySelector('[data-billing-host="203.0.113.10"] .billing-edit-btn')!);
    await waitFor(() => expect(container.querySelector("#billing-dialog")).toBeTruthy());

    // Package mode shows limit input, hides prepaid inputs.
    expect(container.querySelector("#billing-limit-gb")).toBeTruthy();
    expect(container.querySelector("#billing-unit-price")).toBeNull();

    // Switch to prepaid and test invalid empty unit price validation.
    fireEvent.change(container.querySelector("#billing-mode")!, { target: { value: "prepaid" } });
    expect(container.querySelector("#billing-limit-gb")).toBeNull();
    expect(container.querySelector("#billing-unit-price")).toBeTruthy();

    fireEvent.submit(container.querySelector("#billing-rule-form")!);
    await waitFor(() => expect(container.querySelector("#billing-err")?.textContent).toContain("流量单价"));
    expect(container.querySelector("#billing-unit-price")?.getAttribute("aria-invalid")).toBe("true");
    expect(postCalls).toHaveLength(0);

    // Fill prepaid fields and switch cycle to fixed_days.
    fireEvent.change(container.querySelector("#billing-direction")!, { target: { value: "rx_plus_tx" } });
    fireEvent.change(container.querySelector("#billing-cycle-mode")!, { target: { value: "fixed_days" } });
    expect(container.querySelector("#billing-interval-days")).toBeTruthy();
    expect(container.querySelector("#billing-anchor-date")).toBeTruthy();

    fireEvent.input(container.querySelector("#billing-interval-days")!, { target: { value: "30" } });
    fireEvent.input(container.querySelector("#billing-anchor-date")!, { target: { value: "2026-12-01" } });
    fireEvent.input(container.querySelector("#billing-balance")!, { target: { value: "15" } });
    fireEvent.input(container.querySelector("#billing-unit-price")!, { target: { value: "0.12" } });
    fireEvent.input(container.querySelector("#billing-free-tier")!, { target: { value: "1" } });
    fireEvent.input(container.querySelector("#billing-min-balance")!, { target: { value: "1.5" } });

    fireEvent.submit(container.querySelector("#billing-rule-form")!);
    await waitFor(() => {
      const ruleCall = postCalls.find((c) => c.url === "/api/billing/rule");
      expect(ruleCall).toBeTruthy();
      expect(ruleCall?.body.host).toBe("203.0.113.10");
      const rule = ruleCall?.body.rule as Record<string, unknown>;
      expect(rule.mode).toBe("prepaid");
      expect(rule.direction).toBe("rx_plus_tx");
      expect(rule.unit_price_per_gb).toBe(0.12);
      expect(rule.free_tier_gb).toBe(1);
      expect(rule.min_balance_stop).toBe(1.5);
      expect((rule.cycle as Record<string, unknown>).mode).toBe("fixed_days");
      expect((rule.cycle as Record<string, unknown>).interval_days).toBe(30);
      expect((rule.cycle as Record<string, unknown>).anchor_at).toBe("2026-12-01T00:00:00Z");
    });
    await waitFor(() => expect(billingGets).toBeGreaterThanOrEqual(1));
    await waitFor(() => expect(container.querySelector("#billing-dialog")).toBeNull());
    expect(container.textContent).toContain("已保存 CN-Relay-01 计费规则");

    // Verify NodesSection drawer also exposes the billing modal trigger.
    const manageBtns = container.querySelectorAll("#nodes-list button[aria-expanded]");
    fireEvent.click(manageBtns[1]);
    const drawer = container.querySelector("#nodes-list .node-drawer")!;
    const drawerBillingBtn = Array.from(drawer.querySelectorAll("button")).find(
      (btn) => btn.textContent?.includes("计费设置"),
    );
    expect(drawerBillingBtn).toBeTruthy();
    fireEvent.click(drawerBillingBtn!);
    await waitFor(() => expect(container.querySelector("#billing-dialog")?.textContent).toContain("US-GCP-Exit"));
  });

  it("handles topup (prepaid only), calibrate (sparse numeric fields), and pause/resume actions", async () => {
    const postCalls: Array<{ url: string; body: Record<string, unknown> }> = [];
    const billingData = makeMixedBilling();

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (init?.method === "POST") {
          postCalls.push({ url, body: JSON.parse(String(init.body || "{}")) });
        }
        if (url.includes("/api/bootstrap")) return jsonRes(makeBillingBootstrap(billingData));
        if (url === "/api/billing") return jsonRes(billingData);
        return jsonRes({ ok: true });
      }),
    );

    const { container, getByText } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector('[data-billing-host="198.51.100.20"]')).toBeTruthy());

    // Open prepaid host modal -> Actions tab
    fireEvent.click(container.querySelector('[data-billing-host="198.51.100.20"] .billing-edit-btn')!);
    await waitFor(() => expect(container.querySelector("#billing-dialog")).toBeTruthy());
    fireEvent.click(getByText("账务操作"));

    // Prepaid shows topup form
    await waitFor(() => expect(container.querySelector("#billing-topup-form")).toBeTruthy());
    fireEvent.input(container.querySelector("#billing-topup-amount")!, { target: { value: "25" } });
    fireEvent.input(container.querySelector("#billing-topup-note")!, { target: { value: "年终充值" } });
    fireEvent.submit(container.querySelector("#billing-topup-form")!);
    await waitFor(() => {
      const topup = postCalls.find((c) => c.url === "/api/billing/topup");
      expect(topup?.body).toEqual({ host: "198.51.100.20", amount: 25, note: "年终充值" });
      expect(container.querySelector("#billing-calibrate-form button[type='submit']")?.hasAttribute("disabled")).toBe(false);
    });

    // Calibrate only sends provided numeric keys
    fireEvent.input(container.querySelector("#billing-cal-total")!, { target: { value: "18.5" } });
    fireEvent.input(container.querySelector("#billing-cal-balance")!, { target: { value: "8.4" } });
    fireEvent.submit(container.querySelector("#billing-calibrate-form")!);
    await waitFor(() => {
      const cal = postCalls.find((c) => c.url === "/api/billing/calibrate");
      expect(cal?.body).toEqual({ host: "198.51.100.20", target_total_gb: 18.5, actual_balance: 8.4 });
      expect(container.querySelector("#billing-calibrate-form button[type='submit']")?.hasAttribute("disabled")).toBe(false);
    });

    // Pause active host
    fireEvent.click(getByText("暂停服务"));
    await waitFor(() => {
      const res = postCalls.find((c) => c.url === "/api/billing/resume" && c.body.paused === true);
      expect(res?.body).toEqual({ host: "198.51.100.20", paused: true });
      expect(container.textContent).toContain("已暂停 US-GCP-Exit");
    });

    // Close and open manual-paused unlimited host -> topup hidden, resume shown
    fireEvent.click(getByText("完成"));
    await waitFor(() => expect(container.querySelector("#billing-dialog")).toBeNull());

    fireEvent.click(container.querySelector('[data-billing-host="192.0.2.30"] .billing-edit-btn')!);
    await waitFor(() => expect(container.querySelector("#billing-dialog")).toBeTruthy());
    fireEvent.click(getByText("账务操作"));
    expect(container.querySelector("#billing-topup-form")).toBeNull();
    fireEvent.click(getByText("恢复服务"));
    await waitFor(() => {
      const res = postCalls.find((c) => c.url === "/api/billing/resume" && c.body.paused === false);
      expect(res?.body).toEqual({ host: "192.0.2.30", paused: false });
    });
  });

  it("keeps legacy single-master Tencent Cloud quota bar intact when no billing rule or remote agent exists", async () => {
    const legacyCloudBootstrap: BootstrapWithBilling = {
      ok: true,
      user: { username: "admin" },
      settings: { domain: "panel.example.invalid", sub_token: "abcd1234", quota_threshold: 85 },
      nodes: [
        { name: "tc-master", host: "203.0.113.10", port: 443, role: "exit", type: "vless", enabled: true, local: true },
      ],
      quota: {
        ok: true,
        usage_fresh: true,
        guards: [
          {
            name: "tc-master",
            ip: "203.0.113.10",
            used_gb: 120,
            total_gb: 1000,
            percent: 12,
            status: "normal",
            source: "cloud_api",
            stale: false,
            paused: false,
            reset_day: 15,
          },
        ],
      },
      traffic: {
        ok: true,
        as_of: "2026-12-26",
        daily_source: "cloud_api",
        daily: [{ date: "2026-12-26", gb: 10 }],
        nodes: { "203.0.113.10": { name: "tc-master", host: "203.0.113.10", used_gb: 120, total_gb: 1000, stale: false } },
      },
      billing: {
        ok: true,
        fleet_total: {
          host_count: 1,
          online_agents: 0,
          this_cycle_rx_gb: 0,
          this_cycle_tx_gb: 120,
          this_cycle_billed_gb: 120,
          by_role_billed_gb: { exit: 120 },
          mixed_relay_and_exit: false,
          estimated_cost_by_currency: {},
        },
        hosts: {
          "203.0.113.10": {
            host: "203.0.113.10",
            name: "tc-master",
            role: "exit",
            local: true,
            rule_configured: false,
            agent_registered: false,
            agent_online: true,
            singbox_active: true,
            quota_paused: false,
            manual_paused: false,
            data_source: "cloud_api",
            rule: {
              mode: "unlimited",
              direction: "tx_only",
              currency: "USD",
              cycle: { mode: "monthly", reset_day: 1 },
              balance_anchor: { amount: 0 },
              auto_pause: true,
            },
            status: {
              mode: "package",
              direction: "tx_only",
              currency: "USD",
              effective_rx_bytes: 0,
              effective_tx_bytes: 120 * 1024 ** 3,
              billed_bytes: 120 * 1024 ** 3,
              effective_rx_gb: 0,
              effective_tx_gb: 120,
              billed_gb: 120,
              billable_gb: 0,
              limit_gb: 1000,
              cycle_cost: 0,
              percent: 12,
              warn_pct: 75,
              trip_pct: 85,
              state: "ok",
              should_pause: false,
              auto_pause: true,
              remaining_allowance_bytes: -1,
            },
          },
        },
      },
      status: { "tc-master": { ok: true, ms: 20 } },
    };

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).includes("/api/bootstrap")) return jsonRes(legacyCloudBootstrap);
        return jsonRes({ ok: true });
      }),
    );

    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.textContent).toContain("120.0"));
    expect(container.textContent).toContain("/ 1000 GB");
    expect(container.textContent).not.toContain("全网本期计费");
  });

  it("re-enables auto_pause by default when switching an unlimited host to prepaid or package", async () => {
    const billing = makeMixedBilling();
    // Simulate a host previously saved in unlimited mode with auto_pause=false (v1.4.0 E2E bug).
    billing.hosts["192.0.2.30"].rule.mode = "unlimited";
    billing.hosts["192.0.2.30"].rule.auto_pause = false;
    const boot = makeBillingBootstrap(billing);
    const postCalls: { url: string; body: Record<string, unknown> }[] = [];

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (init?.method === "POST") {
          postCalls.push({ url, body: JSON.parse(String(init.body || "{}")) });
          return jsonRes({ ok: true });
        }
        if (url.includes("/api/billing")) return jsonRes(billing);
        if (url.includes("/api/bootstrap")) return jsonRes(boot);
        return jsonRes({ ok: true });
      }),
    );

    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector('[data-billing-host="192.0.2.30"]')).toBeTruthy());

    fireEvent.click(container.querySelector('[data-billing-host="192.0.2.30"] .billing-edit-btn')!);
    await waitFor(() => expect(container.querySelector("#billing-dialog")).toBeTruthy());

    // Switch mode from unlimited -> prepaid; auto-pause checkbox must default back to checked.
    fireEvent.change(container.querySelector("#billing-mode")!, { target: { value: "prepaid" } });
    await waitFor(() => {
      const cb = container.querySelector("#billing-auto-pause") as HTMLInputElement | null;
      expect(cb).toBeTruthy();
      expect(cb!.checked).toBe(true);
    });

    fireEvent.input(container.querySelector("#billing-balance")!, { target: { value: "10" } });
    fireEvent.input(container.querySelector("#billing-unit-price")!, { target: { value: "0.12" } });
    fireEvent.submit(container.querySelector("#billing-rule-form")!);

    await waitFor(() => {
      const call = postCalls.find((c) => c.url === "/api/billing/rule");
      expect(call).toBeTruthy();
      expect((call!.body.rule as Record<string, unknown>).auto_pause).toBe(true);
    });
  });

  it("decouples proxy liveness and meter coverage for v.goodloop.si (provider_meter + unmetered) and supports attach-agent", async () => {
    const svHost = "198.51.100.10";
    const orHost = "203.0.113.20";
    const goodloopBilling: BillingPayload = {
      ok: true,
      fleet_total: {
        host_count: 2,
        online_agents: 0,
        proxy_online_hosts: 2,
        metered_hosts: 1,
        metered_online_hosts: 1,
        unmetered_hosts: 1,
        provider_meter_hosts: 1,
        nic_meter_hosts: 0,
        has_directional: false,
        directional_partial: false,
        meter_stale: false,
        this_cycle_rx_gb: 0,
        this_cycle_tx_gb: 0,
        directional_rx_gb: null,
        directional_tx_gb: null,
        this_cycle_billed_gb: 2.96,
        by_role_billed_gb: { exit: 2.96 },
        mixed_relay_and_exit: false,
        estimated_cost_by_currency: {},
      },
      hosts: {
        [svHost]: {
          host: svHost,
          name: "硅谷",
          role: "exit",
          local: true,
          meter_kind: "provider_meter",
          meter_online: true,
          proxy_online: true,
          has_directional: false,
          can_attach_agent: false,
          stale: false,
          provider_source: "tencent_api",
          rule_configured: false,
          agent_registered: false,
          agent_online: true,
          singbox_active: true,
          quota_paused: false,
          manual_paused: false,
          data_source: "cloud_api",
          rule: {
            mode: "unlimited",
            direction: "tx_only",
            currency: "USD",
            cycle: { mode: "monthly", reset_day: 1 },
            balance_anchor: { amount: 0 },
            auto_pause: true,
          },
          status: {
            mode: "package",
            direction: "tx_only",
            currency: "USD",
            effective_rx_bytes: 0,
            effective_tx_bytes: 0,
            has_directional: false,
            directional_rx_gb: null,
            directional_tx_gb: null,
            billed_bytes: Math.round(2.96 * 1024 ** 3),
            effective_rx_gb: 0,
            effective_tx_gb: 0,
            billed_gb: 2.96,
            billable_gb: 0,
            limit_gb: 512,
            cycle_cost: 0,
            percent: 0.6,
            warn_pct: 75,
            trip_pct: 85,
            state: "ok",
            should_pause: false,
            auto_pause: true,
            remaining_allowance_bytes: -1,
          },
        },
        [orHost]: {
          host: orHost,
          name: "俄勒冈",
          role: "exit",
          local: false,
          meter_kind: "unmetered",
          meter_online: false,
          proxy_online: true,
          has_directional: false,
          can_attach_agent: true,
          stale: false,
          rule_configured: false,
          agent_registered: false,
          agent_online: false,
          singbox_active: false,
          quota_paused: false,
          manual_paused: false,
          data_source: "none",
          rule: {
            mode: "unlimited",
            direction: "tx_only",
            currency: "USD",
            cycle: { mode: "monthly", reset_day: 1 },
            balance_anchor: { amount: 0 },
            auto_pause: true,
          },
          status: {
            mode: "unlimited",
            direction: "tx_only",
            currency: "USD",
            effective_rx_bytes: 0,
            effective_tx_bytes: 0,
            has_directional: false,
            directional_rx_gb: null,
            directional_tx_gb: null,
            billed_bytes: 0,
            effective_rx_gb: 0,
            effective_tx_gb: 0,
            billed_gb: 0,
            billable_gb: 0,
            cycle_cost: 0,
            percent: 0,
            warn_pct: 75,
            trip_pct: 85,
            state: "ok",
            should_pause: false,
            auto_pause: true,
            remaining_allowance_bytes: -1,
          },
        },
      },
    };

    const boot: BootstrapWithBilling = {
      ok: true,
      user: { ok: true, username: "dora" },
      settings: { domain: "panel.example.invalid", sub_token: "tok-gl", version: "v1.4.2", quota_threshold: 85 },
      nodes: [
        { name: "硅谷", host: svHost, port: 443, role: "exit", type: "vless", enabled: true, local: true, health: "ok" },
        { name: "俄勒冈", host: orHost, port: 443, role: "exit", type: "vless", enabled: true, health: "ok" },
      ],
      quota: { ok: true, usage_fresh: true, guards: [] },
      status: { ok: true, 硅谷: { ok: true, ms: 1 }, 俄勒冈: { ok: true, ms: 18 } },
      traffic: { ok: true, partial: false, daily: [], as_of: "2026-12-27" },
      billing: goodloopBilling,
    };

    const attachCalls: Array<Record<string, unknown>> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url === "/api/node/attach-agent" && init?.method === "POST") {
          attachCalls.push(JSON.parse(String(init.body || "{}")));
          return jsonRes({
            ok: true,
            node: "俄勒冈",
            host: orHost,
            expires_in: 900,
            command: "curl -fsSL --proto '=https' --proto-redir '=https' https://panel.example.invalid/join/attach/deadbeef | bash",
          });
        }
        if (url.includes("/api/bootstrap")) return jsonRes(boot);
        return jsonRes({ ok: true });
      }),
    );

    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector(".billing-fleet-section")).toBeTruthy());

    const banner = container.querySelector("#quota-summary-banner")!;
    expect(banner.textContent).toContain("代理 2/2 台在线");
    expect(banner.textContent).toContain("计量覆盖 1/2");
    expect(banner.textContent).not.toContain("1/2 台在线");
    expect(banner.textContent).not.toContain("用量待刷新");
    expect(banner.textContent).toContain("3.0");
    expect(banner.textContent).toContain("云商官方口径");
    expect(banner.querySelector(".usage-hero")?.textContent).not.toMatch(/入\s*[\d.]+\s*\/\s*出\s*[\d.]+\s*GB/);
    expect(banner.textContent).not.toContain("入 0.0 / 出 0.0 GB");
    expect(banner.querySelector(".usage-kpis")).toBeNull();

    const svRow = banner.querySelector(`[data-billing-host="${svHost}"]`)!;
    expect(svRow.getAttribute("data-meter-kind")).toBe("provider_meter");
    expect(svRow.textContent).toContain("云商计量");
    expect(svRow.textContent).toContain("官方口径 · 无分向");

    // Provider-metered host: form mirrors the cloud package and hides the irrelevant direction field.
    fireEvent.click(svRow.querySelector(".billing-edit-btn")!);
    await waitFor(() => expect(container.querySelector("#billing-dialog #billing-mode")).toBeTruthy());
    const billingDlg = container.querySelector("#billing-dialog")!;
    expect(billingDlg.querySelector(".sheet-title")?.textContent).toContain("计费设置 · 硅谷");
    expect((billingDlg.querySelector("#billing-mode") as HTMLSelectElement).value).toBe("package");
    expect((billingDlg.querySelector("#billing-limit-gb") as HTMLInputElement).value).toBe("512");
    expect(billingDlg.querySelector("#billing-direction")).toBeNull();
    expect(billingDlg.querySelector("#billing-currency")).toBeTruthy();
    (billingDlg.querySelector(".sheet-close") as HTMLButtonElement).click();
    await waitFor(() => expect(container.querySelector("#billing-dialog #billing-mode")).toBeNull());

    const orRow = banner.querySelector(`[data-billing-host="${orHost}"]`)!;
    expect(orRow.getAttribute("data-meter-kind")).toBe("unmetered");
    expect(orRow.textContent).toContain("未开启流量统计");
    expect(orRow.textContent).not.toContain("离线");

    const attachBtn = orRow.querySelector(".billing-attach-btn")!;
    expect(attachBtn).toBeTruthy();
    fireEvent.click(attachBtn);

    await waitFor(() => expect(container.querySelector("#attach-agent-dialog")).toBeTruthy());
    await waitFor(() =>
      expect(container.querySelector("#attach-agent-command")?.textContent).toContain("curl -fsSL"),
    );
    expect(attachCalls).toEqual([{ host: orHost, name: "俄勒冈" }]);
  });

  it("renders FleetBillingBanner with attach button for a single remote unmetered host without regressing null/undefined billing", async () => {
    // billing === null keeps legacy empty state
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).includes("/api/bootstrap")) return jsonRes(makeBillingBootstrap(null));
        return jsonRes({ ok: true });
      }),
    );
    const nullView = render(<DashboardApp />);
    await waitFor(() => expect(nullView.container.querySelector("#quota-summary-banner")).toBeTruthy());
    expect(nullView.container.textContent).toContain("等待云账单同步");
    cleanup();
    resetDashboardState();

    // Single remote unmetered host with can_attach_agent: true renders FleetBillingBanner
    const remoteHost = "203.0.113.55";
    const singleRemoteBilling: BillingPayload = {
      ok: true,
      fleet_total: {
        host_count: 1,
        online_agents: 0,
        proxy_online_hosts: 1,
        metered_hosts: 0,
        metered_online_hosts: 0,
        unmetered_hosts: 1,
        has_directional: false,
        directional_partial: false,
        meter_stale: false,
        this_cycle_rx_gb: 0,
        this_cycle_tx_gb: 0,
        this_cycle_billed_gb: 0,
        by_role_billed_gb: {},
        mixed_relay_and_exit: false,
        estimated_cost_by_currency: {},
      },
      hosts: {
        [remoteHost]: {
          host: remoteHost,
          name: "Oregon-Single",
          role: "exit",
          local: false,
          meter_kind: "unmetered",
          meter_online: false,
          proxy_online: true,
          has_directional: false,
          can_attach_agent: true,
          stale: false,
          rule_configured: false,
          agent_registered: false,
          agent_online: false,
          singbox_active: false,
          quota_paused: false,
          manual_paused: false,
          data_source: "none",
          rule: {
            mode: "unlimited",
            direction: "tx_only",
            currency: "USD",
            cycle: { mode: "monthly", reset_day: 1 },
            balance_anchor: { amount: 0 },
            auto_pause: true,
          },
          status: {
            mode: "unlimited",
            direction: "tx_only",
            currency: "USD",
            effective_rx_bytes: 0,
            effective_tx_bytes: 0,
            has_directional: false,
            billed_bytes: 0,
            effective_rx_gb: 0,
            effective_tx_gb: 0,
            billed_gb: 0,
            billable_gb: 0,
            cycle_cost: 0,
            percent: 0,
            warn_pct: 75,
            trip_pct: 85,
            state: "ok",
            should_pause: false,
            auto_pause: true,
            remaining_allowance_bytes: -1,
          },
        },
      },
    };

    const boot: BootstrapWithBilling = {
      ok: true,
      user: { ok: true, username: "admin" },
      settings: { domain: "panel.example.invalid", sub_token: "tok-single", version: "v1.4.2", quota_threshold: 85 },
      nodes: [
        { name: "Oregon-Single", host: remoteHost, port: 443, role: "exit", type: "vless", enabled: true, health: "ok" },
      ],
      quota: { ok: true, usage_fresh: true, guards: [] },
      status: { ok: true, "Oregon-Single": { ok: true, ms: 30 } },
      traffic: { ok: true, partial: false, daily: [], as_of: "2026-12-27" },
      billing: singleRemoteBilling,
    };

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).includes("/api/bootstrap")) return jsonRes(boot);
        return jsonRes({ ok: true });
      }),
    );

    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector(".billing-fleet-section")).toBeTruthy());

    const banner = container.querySelector("#quota-summary-banner")!;
    expect(banner.textContent).not.toContain("等待云账单同步");
    expect(banner.textContent).toContain("未开启流量统计");
    const attachBtn = banner.querySelector(`[data-billing-host="${remoteHost}"] .billing-attach-btn`);
    expect(attachBtn).toBeTruthy();
    expect(attachBtn?.textContent).toContain("开启流量统计");
  });

  it("recognizes tencent_api and provider_meter guard sources as legacy cloud quota on single-master installs", async () => {
    const boot: BootstrapWithBilling = {
      ok: true,
      user: { username: "admin" },
      settings: { domain: "panel.example.invalid", sub_token: "tok-tc", quota_threshold: 85 },
      nodes: [
        { name: "tc-master", host: "203.0.113.10", port: 443, role: "exit", type: "vless", enabled: true, local: true },
      ],
      quota: {
        ok: true,
        usage_fresh: true,
        guards: [
          {
            name: "tc-master",
            ip: "203.0.113.10",
            used_gb: 88,
            total_gb: 500,
            percent: 17.6,
            status: "normal",
            source: "tencent_api",
            meter_kind: "provider_meter",
            stale: false,
            paused: false,
            reset_day: 10,
          } as unknown as NonNullable<BootstrapWithBilling["quota"]["guards"]>[number],
        ],
      },
      traffic: {
        ok: true,
        as_of: "2026-12-27",
        daily_source: "cloud_api",
        daily: [{ date: "2026-12-27", gb: 5 }],
      },
      billing: {
        ok: true,
        fleet_total: {
          host_count: 1,
          online_agents: 0,
          this_cycle_rx_gb: 0,
          this_cycle_tx_gb: 0,
          this_cycle_billed_gb: 88,
          by_role_billed_gb: { exit: 88 },
          mixed_relay_and_exit: false,
          estimated_cost_by_currency: {},
        },
        hosts: {
          "203.0.113.10": {
            host: "203.0.113.10",
            name: "tc-master",
            role: "exit",
            local: true,
            meter_kind: "provider_meter",
            meter_online: true,
            proxy_online: true,
            has_directional: false,
            can_attach_agent: false,
            provider_source: "tencent_api",
            rule_configured: false,
            agent_registered: false,
            agent_online: false,
            singbox_active: true,
            quota_paused: false,
            manual_paused: false,
            data_source: "local_nic",
            rule: {
              mode: "unlimited",
              direction: "tx_only",
              currency: "USD",
              cycle: { mode: "monthly", reset_day: 1 },
              balance_anchor: { amount: 0 },
              auto_pause: true,
            },
            status: {
              mode: "package",
              direction: "tx_only",
              currency: "USD",
              effective_rx_bytes: 10 * 1024 ** 3,
              effective_tx_bytes: 20 * 1024 ** 3,
              billed_bytes: 20 * 1024 ** 3,
              effective_rx_gb: 10,
              effective_tx_gb: 20,
              billed_gb: 20,
              billable_gb: 0,
              limit_gb: 500,
              cycle_cost: 0,
              percent: 4,
              warn_pct: 75,
              trip_pct: 85,
              state: "ok",
              should_pause: false,
              auto_pause: true,
              remaining_allowance_bytes: -1,
            },
          },
        },
      },
      status: { "tc-master": { ok: true, ms: 20 } },
    };

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).includes("/api/bootstrap")) return jsonRes(boot);
        return jsonRes({ ok: true });
      }),
    );

    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.textContent).toContain("88.0"));
    expect(container.textContent).toContain("/ 500 GB");
    expect(container.textContent).not.toContain("全网本期计费");
  });

  it("shows attach-agent button in both banner and node drawer when a billing rule exists without an agent token", async () => {
    const remoteHost = "198.51.100.88";
    const ruleBeforeAgentBilling: BillingPayload = {
      ok: true,
      fleet_total: {
        host_count: 1,
        online_agents: 0,
        proxy_online_hosts: 1,
        metered_hosts: 1,
        metered_online_hosts: 0,
        unmetered_hosts: 0,
        has_directional: true,
        directional_partial: false,
        meter_stale: false,
        this_cycle_rx_gb: 0,
        this_cycle_tx_gb: 0,
        this_cycle_billed_gb: 0,
        by_role_billed_gb: { exit: 0 },
        mixed_relay_and_exit: false,
        estimated_cost_by_currency: { USD: 5 },
      },
      hosts: {
        [remoteHost]: {
          host: remoteHost,
          name: "PreConfigured-Exit",
          role: "exit",
          local: false,
          meter_kind: "nic_meter",
          meter_online: false,
          proxy_online: true,
          has_directional: true,
          can_attach_agent: true,
          stale: false,
          rule_configured: true,
          agent_registered: false,
          agent_online: false,
          singbox_active: false,
          quota_paused: false,
          manual_paused: false,
          data_source: "none",
          rule: {
            mode: "package",
            direction: "tx_only",
            currency: "USD",
            cycle: { mode: "monthly", reset_day: 1 },
            package_limit_gb: 500,
            monthly_fee: 5,
            balance_anchor: { amount: 0 },
            warn_pct: 75,
            trip_pct: 85,
            auto_pause: true,
          },
          status: {
            mode: "package",
            direction: "tx_only",
            currency: "USD",
            effective_rx_bytes: 0,
            effective_tx_bytes: 0,
            billed_bytes: 0,
            effective_rx_gb: 0,
            effective_tx_gb: 0,
            billed_gb: 0,
            billable_gb: 0,
            limit_gb: 500,
            cycle_cost: 0,
            monthly_fee: 5,
            percent: 0,
            warn_pct: 75,
            trip_pct: 85,
            state: "ok",
            should_pause: false,
            auto_pause: true,
            remaining_allowance_bytes: 500 * 1024 ** 3,
          },
        },
      },
    };

    const boot: BootstrapWithBilling = {
      ok: true,
      user: { ok: true, username: "admin" },
      settings: { domain: "panel.example.invalid", sub_token: "tok-rule", version: "v1.4.2", quota_threshold: 85 },
      nodes: [
        { name: "PreConfigured-Exit", host: remoteHost, port: 443, role: "exit", type: "vless", enabled: true, health: "ok" },
      ],
      quota: { ok: true, usage_fresh: true, guards: [] },
      status: { ok: true, "PreConfigured-Exit": { ok: true, ms: 22 } },
      traffic: { ok: true, partial: false, daily: [], as_of: "2026-12-27" },
      billing: ruleBeforeAgentBilling,
    };

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).includes("/api/bootstrap")) return jsonRes(boot);
        return jsonRes({ ok: true });
      }),
    );

    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector(".billing-fleet-section")).toBeTruthy());

    const bannerRow = container.querySelector(`[data-billing-host="${remoteHost}"]`)!;
    expect(bannerRow.getAttribute("data-meter-kind")).toBe("nic_meter");
    const bannerAttach = bannerRow.querySelector(".billing-attach-btn");
    expect(bannerAttach).toBeTruthy();
    expect(bannerAttach?.textContent).toContain("开启流量统计");

    const manageBtn = container.querySelector('[data-node-name="PreConfigured-Exit"] button[aria-expanded]')!;
    fireEvent.click(manageBtn);
    await waitFor(() => {
      const drawer = container.querySelector('[data-node-name="PreConfigured-Exit"] .node-drawer');
      expect(drawer).toBeTruthy();
      expect(drawer?.textContent).toContain("开启流量统计");
    });
  });

  it("keeps TrafficHeatmap month labels spaced across boundary dates and clarifies UTC", () => {
    const boundaryDates = [
      "2026-12-27",
      "2026-12-28",
      "2026-01-01",
      "2026-01-05",
      "2026-02-01",
      "2026-03-01",
      "2026-06-30",
      "2026-09-01",
      "2027-01-03",
      "2028-02-29",
    ];
    for (const date of boundaryDates) {
      const { container, unmount } = render(<TrafficHeatmap daily={[]} asOf={date} />);
      expect(container.textContent).toContain("UTC");
      const labels = Array.from(container.querySelectorAll("text.heat-month"));
      expect(labels.length).toBeGreaterThanOrEqual(10);
      for (let i = 1; i < labels.length; i++) {
        const prevX = Number(labels[i - 1].getAttribute("x"));
        const curX = Number(labels[i].getAttribute("x"));
        const anchor = labels[i].getAttribute("text-anchor") || labels[i].getAttribute("textAnchor");
        const minGap = anchor === "end" ? 56 : 42;
        expect(curX - prevX, `${date}: ${labels[i - 1].textContent}@${prevX} vs ${labels[i].textContent}@${curX}`).toBeGreaterThanOrEqual(minGap);
      }
      unmount();
    }
  });

  it("renders FleetBillingBanner immediately for a fresh single non-Tencent master at 0.0 GB", async () => {
    const masterHost = "203.0.113.77";
    const freshMasterBilling: BillingPayload = {
      ok: true,
      fleet_total: {
        host_count: 1,
        online_agents: 0,
        proxy_online_hosts: 1,
        metered_hosts: 1,
        metered_online_hosts: 1,
        unmetered_hosts: 0,
        provider_meter_hosts: 0,
        nic_meter_hosts: 1,
        has_directional: true,
        directional_partial: false,
        meter_stale: false,
        this_cycle_rx_gb: 0,
        this_cycle_tx_gb: 0,
        directional_rx_gb: 0,
        directional_tx_gb: 0,
        this_cycle_billed_gb: 0,
        by_role_billed_gb: { exit: 0 },
        mixed_relay_and_exit: false,
        estimated_cost_by_currency: {},
      },
      hosts: {
        [masterHost]: {
          host: masterHost,
          name: "Fresh-Master",
          role: "exit",
          local: true,
          meter_kind: "nic_meter",
          meter_online: true,
          proxy_online: true,
          has_directional: true,
          can_attach_agent: false,
          stale: false,
          rule_configured: false,
          agent_registered: false,
          agent_online: true,
          singbox_active: true,
          quota_paused: false,
          manual_paused: false,
          data_source: "local_nic",
          rule: {
            mode: "unlimited",
            direction: "tx_only",
            currency: "USD",
            cycle: { mode: "monthly", reset_day: 1 },
            balance_anchor: { amount: 0 },
            auto_pause: true,
          },
          status: {
            mode: "unlimited",
            direction: "tx_only",
            currency: "USD",
            effective_rx_bytes: 0,
            effective_tx_bytes: 0,
            has_directional: true,
            billed_bytes: 0,
            effective_rx_gb: 0,
            effective_tx_gb: 0,
            billed_gb: 0,
            billable_gb: 0,
            cycle_cost: 0,
            percent: 0,
            warn_pct: 75,
            trip_pct: 85,
            state: "ok",
            should_pause: false,
            auto_pause: true,
            remaining_allowance_bytes: -1,
          },
        },
      },
    };

    const boot: BootstrapWithBilling = {
      ok: true,
      user: { ok: true, username: "admin" },
      settings: { domain: "panel.example.invalid", sub_token: "tok-fresh-master", version: APP_VERSION, quota_threshold: 85 },
      nodes: [
        { name: "Fresh-Master", host: masterHost, port: 443, role: "exit", type: "vless", enabled: true, local: true, health: "ok" },
      ],
      quota: { ok: true, usage_fresh: true, guards: [] },
      status: { ok: true, "Fresh-Master": { ok: true, ms: 10 } },
      traffic: { ok: true, partial: false, daily: [], as_of: "2026-12-28" },
      billing: freshMasterBilling,
    };

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).includes("/api/bootstrap")) return jsonRes(boot);
        return jsonRes({ ok: true });
      }),
    );

    const { container } = render(<DashboardApp />);
    await waitFor(() => expect(container.querySelector(".billing-fleet-section")).toBeTruthy());

    const banner = container.querySelector("#quota-summary-banner")!;
    expect(banner.textContent).not.toContain("等待云账单同步");
    expect(banner.textContent).toContain("计量在线");
    expect(banner.textContent).toContain("代理 1/1 台在线 · 计量 1/1 台在线");
  });
});
