import { describe, expect, it, vi } from "vitest";
import { act } from "@testing-library/preact";
import { hydrate, render } from "preact";
import renderToString from "preact-render-to-string";
import { DashboardApp } from "../pages/DashboardApp";
import { ChangePasswordApp } from "../pages/ChangePasswordApp";
import { LocalSetupApp } from "../pages/LocalSetupApp";
import { LocalVaultApp } from "../pages/LocalVaultApp";
import { resetDashboardState, nodes, billing } from "../dashboard/state";
import type { BillingPayload } from "../dashboard/api";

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

const TRACKED_ATTRS = ["hidden", "popover", "popovertarget", "disabled", "aria-expanded"] as const;

function snapshotInteractiveAttrs(root: HTMLElement): string[] {
  const out: string[] = [];
  root.querySelectorAll("[id], button, details, dialog, [popover]").forEach((el) => {
    const tag = el.tagName.toLowerCase();
    const id = el.getAttribute("id") || "";
    const parts = TRACKED_ATTRS.map((attr) => {
      const has = el.hasAttribute(attr);
      return has ? `${attr}=${JSON.stringify(el.getAttribute(attr) ?? "")}` : "";
    }).filter(Boolean);
    if (parts.length > 0) {
      out.push(`${tag}#${id}:${parts.join(",")}`);
    }
  });
  return out;
}

describe("P12 SSR -> hydrate() convergence across all entry points", () => {
  it("converges hydrated DOM to fresh client render across randomized states and popover support", async () => {
    const rng = mulberry32(2026122912);
    const origShowPopover = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "showPopover");
    const origHidePopover = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "hidePopover");
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ ok: false }), { status: 404 })));

    const entries = [
      { name: "DashboardApp", Comp: DashboardApp },
      { name: "ChangePasswordApp", Comp: ChangePasswordApp },
      { name: "LocalSetupApp", Comp: LocalSetupApp },
      { name: "LocalVaultApp", Comp: LocalVaultApp },
    ] as const;

    try {
      for (let iter = 0; iter < 8; iter++) {
        const usePopover = iter % 2 === 0;
        if (usePopover) {
          Object.defineProperty(HTMLElement.prototype, "showPopover", {
            configurable: true,
            value: function showPopover() {},
          });
          Object.defineProperty(HTMLElement.prototype, "hidePopover", {
            configurable: true,
            value: function hidePopover() {},
          });
        } else {
          // Simulate browser without native Popover API.
          delete (HTMLElement.prototype as { showPopover?: unknown }).showPopover;
          delete (HTMLElement.prototype as { hidePopover?: unknown }).hidePopover;
        }

        const pickLang = rng() > 0.5 ? "zh" : "en";
        const populateNodes = rng() > 0.4;

        for (const { name, Comp } of entries) {
          resetDashboardState();
          document.documentElement.lang = pickLang === "zh" ? "zh-CN" : "en";
          if (name === "DashboardApp" && populateNodes) {
            nodes.value = [
              {
                name: "sv-1",
                host: "198.51.100.1",
                port: 443,
                role: "exit",
                type: "vless",
                enabled: true,
                local: true,
                quota_control_managed: true,
              },
            ];
            billing.value = {
              ok: true,
              fleet_total: {
                host_count: 1,
                online_agents: 1,
                this_cycle_rx_gb: 0,
                this_cycle_tx_gb: 0,
                this_cycle_billed_gb: 3.7,
                by_role_billed_gb: { exit: 3.7 },
                mixed_relay_and_exit: false,
                estimated_cost_by_currency: {},
              },
              hosts: {},
            } satisfies BillingPayload;
          }

          // SSR -> hydrate
          const ssrHtml = renderToString(<Comp />);
          const hydratedRoot = document.createElement("div");
          hydratedRoot.innerHTML = ssrHtml;
          document.body.appendChild(hydratedRoot);
          await act(async () => {
            hydrate(<Comp />, hydratedRoot);
          });

          // Fresh client render
          const clientRoot = document.createElement("div");
          document.body.appendChild(clientRoot);
          await act(async () => {
            render(<Comp />, clientRoot);
          });

          const hAttrs = snapshotInteractiveAttrs(hydratedRoot);
          const cAttrs = snapshotInteractiveAttrs(clientRoot);
          expect(hAttrs, `${name} iter=${iter} popover=${usePopover} lang=${pickLang}`).toEqual(cAttrs);

          // Specific v1.5.5 regression guard: Topbar popover menu must never stay stuck with hidden="".
          if (name === "DashboardApp" && usePopover) {
            const menu = hydratedRoot.querySelector("#topbar-more-menu");
            expect(menu, "DashboardApp missing #topbar-more-menu").not.toBeNull();
            expect(menu?.hasAttribute("hidden"), "Topbar popover menu stuck hidden after hydrate()").toBe(false);
            expect(menu?.getAttribute("popover")).toBe("auto");
          }

          await act(async () => {
            render(null, hydratedRoot);
            render(null, clientRoot);
          });
          hydratedRoot.remove();
          clientRoot.remove();
        }
      }
    } finally {
      vi.unstubAllGlobals();
      if (origShowPopover) {
        Object.defineProperty(HTMLElement.prototype, "showPopover", origShowPopover);
      } else {
        delete (HTMLElement.prototype as { showPopover?: unknown }).showPopover;
      }
      if (origHidePopover) {
        Object.defineProperty(HTMLElement.prototype, "hidePopover", origHidePopover);
      } else {
        delete (HTMLElement.prototype as { hidePopover?: unknown }).hidePopover;
      }
      resetDashboardState();
    }
  }, 20_000);
});
