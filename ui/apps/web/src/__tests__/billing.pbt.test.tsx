import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, waitFor } from "@testing-library/preact";
import { Modals } from "../dashboard/Modals";
import { activeModal, billing, resetDashboardState } from "../dashboard/state";
import type { BillingMode, BillingPayload, HostBillingRule } from "../dashboard/api";

const HOST = "192.0.2.42";
const NODE_NAME = "JP-PBT-Node";
const ALL_MODES: readonly BillingMode[] = ["unlimited", "package", "prepaid"];

function mulberry32(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function pick<T>(rng: () => number, items: readonly T[]): T {
  return items[Math.floor(rng() * items.length)];
}

function jsonRes(body: unknown, statusCode = 200): Response {
  return new Response(JSON.stringify(body), {
    status: statusCode,
    headers: { "Content-Type": "application/json" },
  });
}

function makeBillingFixture(rule: HostBillingRule): BillingPayload {
  return {
    ok: true,
    fleet_total: {
      host_count: 1,
      online_agents: 1,
      this_cycle_rx_gb: 5,
      this_cycle_tx_gb: 10,
      this_cycle_billed_gb: 10,
      by_role_billed_gb: { exit: 10 },
      mixed_relay_and_exit: false,
      estimated_cost_by_currency: { USD: 0 },
    },
    hosts: {
      [HOST]: {
        host: HOST,
        name: NODE_NAME,
        role: "exit",
        local: false,
        rule_configured: true,
        agent_registered: true,
        agent_online: true,
        singbox_active: true,
        quota_paused: false,
        manual_paused: false,
        data_source: "agent",
        rule,
        status: {
          mode: rule.mode,
          direction: rule.direction,
          currency: rule.currency || "USD",
          effective_rx_bytes: 5 * 1024 ** 3,
          effective_tx_bytes: 10 * 1024 ** 3,
          billed_bytes: 10 * 1024 ** 3,
          effective_rx_gb: 5,
          effective_tx_gb: 10,
          billed_gb: 10,
          billable_gb: 10,
          cycle_cost: 0,
          percent: 0,
          warn_pct: rule.warn_pct ?? 75,
          trip_pct: rule.trip_pct ?? 85,
          state: "ok",
          should_pause: false,
          auto_pause: rule.auto_pause,
          remaining_allowance_bytes: -1,
        },
      },
    },
  };
}

function makeBaseRule(mode: BillingMode, autoPause: boolean, rev: number): HostBillingRule {
  return {
    mode,
    direction: "tx_only",
    currency: "USD",
    cycle: { mode: "monthly", reset_day: 1 },
    package_limit_gb: 500,
    monthly_fee: 0,
    unit_price_per_gb: 0.12,
    free_tier_gb: 1,
    min_balance_stop: 1,
    monthly_budget_cap: 0,
    balance_anchor: { amount: 10, cost_at_anchor: 0 },
    warn_pct: 75,
    trip_pct: 85,
    auto_pause: autoPause,
    updated_at: `2026-12-26T00:00:${String(rev % 60).padStart(2, "0")}.${String(rev).padStart(3, "0")}Z`,
  };
}

interface BillingHarness {
  getServerRule: () => HostBillingRule;
  postedRules: Partial<HostBillingRule>[];
  openModal: () => Promise<HTMLElement>;
  switchMode: (dialog: HTMLElement, nextMode: BillingMode) => Promise<void>;
  setAutoPauseCheckbox: (dialog: HTMLElement, checked: boolean) => Promise<void>;
  saveRule: (dialog: HTMLElement, expectedMode: BillingMode) => Promise<Partial<HostBillingRule>>;
}

function createHarness(initialMode: BillingMode, initialAutoPause: boolean): BillingHarness {
  let rev = 1;
  let serverRule = makeBaseRule(initialMode, initialAutoPause, rev);
  const postedRules: Partial<HostBillingRule>[] = [];

  billing.value = makeBillingFixture(serverRule);

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/billing/rule" && init?.method === "POST") {
        const body = JSON.parse(String(init.body || "{}")) as { rule?: Partial<HostBillingRule> };
        const patch = body.rule || {};
        postedRules.push(patch);
        rev += 1;
        serverRule = {
          ...serverRule,
          ...patch,
          cycle: patch.cycle ? { ...serverRule.cycle, ...patch.cycle } : serverRule.cycle,
          balance_anchor: patch.balance_anchor
            ? { ...serverRule.balance_anchor, ...patch.balance_anchor }
            : serverRule.balance_anchor,
          updated_at: `2026-12-26T00:00:${String(rev % 60).padStart(2, "0")}.${String(rev).padStart(3, "0")}Z`,
        };
        return jsonRes({ ok: true, host: HOST, rule: serverRule });
      }
      if (url.includes("/api/billing")) return jsonRes(makeBillingFixture(serverRule));
      if (url.includes("/api/bootstrap")) {
        return jsonRes({ ok: true, billing: makeBillingFixture(serverRule), nodes: [], settings: {} });
      }
      return jsonRes({ ok: true });
    }),
  );

  const openModal = async (): Promise<HTMLElement> => {
    billing.value = makeBillingFixture(serverRule);
    activeModal.value = { kind: "billing", host: HOST, nodeName: NODE_NAME };
    await waitFor(() => {
      const dlg = document.querySelector("#billing-dialog");
      expect(dlg).toBeTruthy();
      expect(dlg!.querySelector("#billing-mode")).toBeTruthy();
    });
    return document.querySelector("#billing-dialog") as HTMLElement;
  };

  const switchMode = async (dialog: HTMLElement, nextMode: BillingMode) => {
    const select = dialog.querySelector("#billing-mode") as HTMLSelectElement;
    fireEvent.change(select, { target: { value: nextMode } });
    await waitFor(() => {
      expect((dialog.querySelector("#billing-mode") as HTMLSelectElement).value).toBe(nextMode);
      const cb = dialog.querySelector("#billing-auto-pause");
      if (nextMode === "unlimited") {
        expect(cb).toBeNull();
      } else {
        expect(cb).toBeTruthy();
      }
    });
  };

  const setAutoPauseCheckbox = async (dialog: HTMLElement, checked: boolean) => {
    const cb = dialog.querySelector("#billing-auto-pause") as HTMLInputElement | null;
    expect(cb).toBeTruthy();
    if (cb!.checked !== checked) {
      fireEvent.click(cb!);
      await waitFor(() => {
        expect((dialog.querySelector("#billing-auto-pause") as HTMLInputElement).checked).toBe(checked);
      });
    }
  };

  const saveRule = async (dialog: HTMLElement, expectedMode: BillingMode): Promise<Partial<HostBillingRule>> => {
    if (expectedMode === "package") {
      fireEvent.input(dialog.querySelector("#billing-limit-gb")!, { target: { value: "500" } });
    } else if (expectedMode === "prepaid") {
      fireEvent.input(dialog.querySelector("#billing-unit-price")!, { target: { value: "0.12" } });
      fireEvent.input(dialog.querySelector("#billing-balance")!, { target: { value: "10" } });
    }
    const before = postedRules.length;
    fireEvent.submit(dialog.querySelector("#billing-rule-form")!);
    await waitFor(() => {
      expect(postedRules.length).toBe(before + 1);
      expect(activeModal.value).toBeNull();
    });
    return postedRules[postedRules.length - 1];
  };

  return {
    getServerRule: () => serverRule,
    postedRules,
    openModal,
    switchMode,
    setAutoPauseCheckbox,
    saveRule,
  };
}

describe("BillingModal auto_pause state-transition PBT (bd84943)", () => {
  beforeEach(() => {
    resetDashboardState();
    vi.restoreAllMocks();
  });

  afterEach(() => {
    cleanup();
    resetDashboardState();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("holds auto_pause invariants across 120 seeded mode transition sequences", async () => {
    const rng = mulberry32(0xbd84943);
    render(<Modals />);

    for (let trial = 0; trial < 120; trial += 1) {
      const initMode = ALL_MODES[trial % ALL_MODES.length];
      const initAutoPause = trial % 6 < 3 ? false : rng() < 0.5;
      const harness = createHarness(initMode, initAutoPause);

      let dialog = await harness.openModal();
      let mode: BillingMode = initMode;
      // Only treat false as an explicit opt-out when the persisted rule is in a controlled mode.
      let explicitUncheck = initMode !== "unlimited" && initAutoPause === false;
      const trace: string[] = [`trial=${trial} init=(${initMode}, auto_pause=${initAutoPause})`];

      const steps = 2 + Math.floor(rng() * 6);
      for (let step = 0; step < steps; step += 1) {
        const roll = rng();
        if (roll < 0.55) {
          const nextMode = pick(rng, ALL_MODES);
          await harness.switchMode(dialog, nextMode);
          if (mode === "unlimited" && nextMode !== "unlimited") {
            explicitUncheck = false;
          }
          mode = nextMode;
          trace.push(`switch->${nextMode}`);
          if (mode !== "unlimited") {
            const cb = dialog.querySelector("#billing-auto-pause") as HTMLInputElement;
            expect(cb.checked, trace.join(" | ")).toBe(!explicitUncheck);
          }
        } else if (roll < 0.85 && mode !== "unlimited") {
          const targetChecked = rng() < 0.45;
          await harness.setAutoPauseCheckbox(dialog, targetChecked);
          explicitUncheck = !targetChecked;
          trace.push(`toggle->${targetChecked}`);
        } else {
          const saved = await harness.saveRule(dialog, mode);
          trace.push(`save(${mode})=>${String(saved.auto_pause)}`);
          if (mode !== "unlimited") {
            expect(saved.auto_pause, trace.join(" | ")).toBe(!explicitUncheck);
          }
          // Reopen after saving; a saved unlimited rule must never trap later controlled transitions.
          dialog = await harness.openModal();
          mode = harness.getServerRule().mode;
          explicitUncheck = mode !== "unlimited" && harness.getServerRule().auto_pause === false;
          trace.push(`reopen(${mode}, auto_pause=${harness.getServerRule().auto_pause})`);
        }
      }

      // Final save check; if ending in unlimited, save it then reopen and enter a controlled mode.
      if (mode === "unlimited") {
        const savedUnlimited = await harness.saveRule(dialog, "unlimited");
        trace.push(`finalSave(unlimited)=>${String(savedUnlimited.auto_pause)}`);
        dialog = await harness.openModal();
        const followMode: BillingMode = rng() < 0.5 ? "package" : "prepaid";
        await harness.switchMode(dialog, followMode);
        const cb = dialog.querySelector("#billing-auto-pause") as HTMLInputElement;
        expect(cb.checked, trace.join(" | ")).toBe(true);
        const savedFollow = await harness.saveRule(dialog, followMode);
        trace.push(`reopen->${followMode}=>${String(savedFollow.auto_pause)}`);
        expect(savedFollow.auto_pause, trace.join(" | ")).toBe(true);
      } else {
        const savedFinal = await harness.saveRule(dialog, mode);
        trace.push(`finalSave(${mode})=>${String(savedFinal.auto_pause)}`);
        expect(savedFinal.auto_pause, trace.join(" | ")).toBe(!explicitUncheck);
      }
    }
  }, 30000);

  it("never lets saving in unlimited with auto_pause=false trap later package or prepaid saves", async () => {
    render(<Modals />);
    for (const targetMode of ["package", "prepaid"] as const) {
      const harness = createHarness("package", true);
      let dialog = await harness.openModal();
      await harness.setAutoPauseCheckbox(dialog, false);
      await harness.switchMode(dialog, "unlimited");
      const unlimitedSaved = await harness.saveRule(dialog, "unlimited");
      expect(unlimitedSaved.mode).toBe("unlimited");
      expect(unlimitedSaved.auto_pause).toBe(false);

      dialog = await harness.openModal();
      await harness.switchMode(dialog, targetMode);
      const cb = dialog.querySelector("#billing-auto-pause") as HTMLInputElement;
      expect(cb.checked).toBe(true);
      const targetSaved = await harness.saveRule(dialog, targetMode);
      expect(targetSaved.mode).toBe(targetMode);
      expect(targetSaved.auto_pause).toBe(true);
    }
  });

  it("preserves explicit user unchecking and rechecking across controlled modes", async () => {
    render(<Modals />);
    const harness = createHarness("package", true);
    const dialog = await harness.openModal();

    await harness.setAutoPauseCheckbox(dialog, false);
    await harness.switchMode(dialog, "prepaid");
    expect((dialog.querySelector("#billing-auto-pause") as HTMLInputElement).checked).toBe(false);
    const savedOff = await harness.saveRule(dialog, "prepaid");
    expect(savedOff.auto_pause).toBe(false);

    const reopened = await harness.openModal();
    await harness.switchMode(reopened, "package");
    expect((reopened.querySelector("#billing-auto-pause") as HTMLInputElement).checked).toBe(false);
    await harness.setAutoPauseCheckbox(reopened, true);
    const savedOn = await harness.saveRule(reopened, "package");
    expect(savedOn.auto_pause).toBe(true);
  });
});
