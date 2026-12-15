import { cleanup, fireEvent, render, waitFor } from "@testing-library/preact";
import { afterEach, describe, expect, it, vi } from "vitest";
import { LocalVaultApp } from "../pages/LocalVaultApp";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.history.replaceState({}, "", "/vault");
});

describe("LocalVaultApp", () => {
  it("renders SSH slot, validates port, submits to /api/vault/submit, and clears secrets", async () => {
    window.history.replaceState({}, "", "/vault?req=req-ssh-1");
    const fetchMock = vi.fn(async (url: string) => {
      if (url.startsWith("/api/vault/status")) {
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({ state: "pending", slot: "ssh", label: "主控", target_hint: "203.0.113.10" }),
        };
      }
      if (url === "/api/vault/submit") {
        return {
          ok: true,
          status: 200,
          text: async () =>
            JSON.stringify({
              handle: "vh_123456",
              summary: { username: "root", host: "203.0.113.10", ssh_port: 22 },
            }),
        };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    });
    vi.stubGlobal("fetch", fetchMock);

    const { container } = render(<LocalVaultApp />);
    await waitFor(() => {
      expect((container.querySelector("#vault-card") as HTMLElement)?.hidden).toBe(false);
    });

    const host = container.querySelector("#vault-ssh-host") as HTMLInputElement;
    const cred = container.querySelector("#vault-ssh-credential") as HTMLInputElement;
    const form = container.querySelector("#vault-form") as HTMLFormElement;

    fireEvent.input(host, { target: { value: "203.0.113.10:99999" } });
    fireEvent.submit(form);
    await waitFor(() => {
      expect(container.querySelector("#vault-status")?.textContent).toContain("65535");
    });

    fireEvent.input(host, { target: { value: "203.0.113.10" } });
    fireEvent.input(cred, { target: { value: "MyServerPass!99" } });
    fireEvent.submit(form);

    await waitFor(() => {
      expect((container.querySelector("#vault-done") as HTMLElement)?.hidden).toBe(false);
      expect(container.querySelector("#vault-handle-out")?.textContent).toBe("vh_123456");
    });
    expect(cred.value).toBe("");
  });

  it("cancels webshare_isp slot via /api/vault/cancel", async () => {
    window.history.replaceState({}, "", "/vault?req=req-isp-1");
    const fetchMock = vi.fn(async (url: string) => {
      if (url.startsWith("/api/vault/status")) {
        return { ok: true, status: 200, text: async () => JSON.stringify({ state: "pending", slot: "webshare_isp" }) };
      }
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true }) };
    });
    vi.stubGlobal("fetch", fetchMock);

    const { container } = render(<LocalVaultApp />);
    await waitFor(() => {
      expect((container.querySelector("#slot-webshare_isp") as HTMLElement)?.hidden).toBe(false);
    });

    fireEvent.click(container.querySelector("#vault-cancel") as HTMLButtonElement);
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        "/api/vault/cancel",
        expect.objectContaining({ method: "POST" }),
      );
      expect(container.querySelector("#vault-status")?.textContent).toContain("已取消");
    });
  });
});
