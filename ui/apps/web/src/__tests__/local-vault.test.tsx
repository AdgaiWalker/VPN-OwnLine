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
    const cred = container.querySelector("#vault-ssh-credential") as HTMLTextAreaElement;
    const form = container.querySelector("#vault-form") as HTMLFormElement;
    expect(cred.tagName).toBe("TEXTAREA");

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

  it("clears prior SSH private key when typing password and sets data-kind=error on invalid port", async () => {
    window.history.replaceState({}, "", "/vault?req=req-ssh-2");
    const submitted: Array<{ payload?: Record<string, unknown> }> = [];
    const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
      if (url.startsWith("/api/vault/status")) {
        return { ok: true, status: 200, text: async () => JSON.stringify({ state: "pending", slot: "ssh" }) };
      }
      if (url === "/api/vault/submit") {
        submitted.push(JSON.parse(String(init?.body || "{}")));
        return { ok: true, status: 200, text: async () => JSON.stringify({ handle: "vh_ok", summary: { host: "203.0.113.10" } }) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    });
    vi.stubGlobal("fetch", fetchMock);

    const { container } = render(<LocalVaultApp />);
    await waitFor(() => expect((container.querySelector("#vault-card") as HTMLElement)?.hidden).toBe(false));

    const host = container.querySelector("#vault-ssh-host") as HTMLInputElement;
    const cred = container.querySelector("#vault-ssh-credential") as HTMLTextAreaElement;
    fireEvent.input(host, { target: { value: "203.0.113.10:99999" } });
    fireEvent.submit(container.querySelector("#vault-form") as HTMLFormElement);
    expect(container.querySelector("#vault-status")?.getAttribute("data-kind")).toBe("error");

    fireEvent.input(host, { target: { value: "203.0.113.10" } });
    fireEvent.input(cred, { target: { value: "-----BEGIN OPENSSH PRIVATE KEY-----abc-----END OPENSSH PRIVATE KEY-----" } });
    expect((container.querySelector("#vault-ssh-key-status") as HTMLElement)?.hidden).toBe(true);

    fireEvent.input(cred, { target: { value: "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----" } });
    expect((container.querySelector("#vault-ssh-key-status") as HTMLElement)?.hidden).toBe(false);

    fireEvent.input(cred, { target: { value: "OverridePass!2026" } });
    expect((container.querySelector("#vault-ssh-key-status") as HTMLElement)?.hidden).toBe(true);

    fireEvent.submit(container.querySelector("#vault-form") as HTMLFormElement);
    await waitFor(() => expect(submitted.length).toBe(1));
    expect(submitted[0].payload?.password).toBe("OverridePass!2026");
    expect(submitted[0].payload?.private_key).toBeUndefined();
  });
});
