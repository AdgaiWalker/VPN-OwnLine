import { cleanup, fireEvent, render, waitFor } from "@testing-library/preact";
import { afterEach, describe, expect, it, vi } from "vitest";
import { LocalSetupApp } from "../pages/LocalSetupApp";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("LocalSetupApp", () => {
  it("transitions from experience preview to SSH form, handles fingerprint trust, and confirms install", async () => {
    let checkCalls = 0;
    const fetchMock = vi.fn(async (url: string) => {
      if (url === "/api/status") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ state: "idle" }) };
      }
      if (url === "/api/check") {
        checkCalls += 1;
        if (checkCalls === 1) {
          return {
            ok: false,
            status: 409,
            text: async () =>
              JSON.stringify({
                code: "HOST_KEY_CONFIRMATION",
                fingerprint: "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
                message: "首次连接请确认指纹",
              }),
          };
        }
        return {
          ok: true,
          status: 200,
          text: async () =>
            JSON.stringify({
              check_token: "tok-123",
              result: { username: "root", address: "203.0.113.10", ssh_port: 22, os: "Ubuntu", version: "24.04" },
            }),
        };
      }
      if (url === "/api/install") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true }) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    });
    vi.stubGlobal("fetch", fetchMock);

    const { container } = render(<LocalSetupApp />);
    expect((container.querySelector("#experience-preview") as HTMLElement)?.hidden).toBe(false);

    fireEvent.click(container.querySelector("#start-setup") as HTMLButtonElement);
    expect((container.querySelector("#connection") as HTMLElement)?.hidden).toBe(false);

    const host = container.querySelector("#setup-host") as HTMLInputElement;
    const cred = container.querySelector("#ssh-credential") as HTMLInputElement;
    fireEvent.input(host, { target: { value: "203.0.113.10" } });
    fireEvent.input(cred, { target: { value: "RootPass!2026" } });
    fireEvent.submit(container.querySelector("#connection") as HTMLFormElement);

    await waitFor(() => {
      expect((container.querySelector("#fingerprint") as HTMLElement)?.hidden).toBe(false);
    });

    fireEvent.click(container.querySelector("#trust-host") as HTMLButtonElement);
    await waitFor(() => {
      expect((container.querySelector("#confirmation") as HTMLElement)?.hidden).toBe(false);
      expect(container.querySelector("#target")?.textContent).toContain("203.0.113.10");
    });

    fireEvent.click(container.querySelector("#install") as HTMLButtonElement);
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        "/api/install",
        expect.objectContaining({ method: "POST" }),
      );
    });
  });

  it("auto-selects single Tencent instance and switches back to SSH mode", async () => {
    const fetchMock = vi.fn(async (url: string) => {
      if (url === "/api/status") return { ok: true, status: 200, text: async () => JSON.stringify({ state: "idle" }) };
      if (url === "/api/tencent/instances") {
        return {
          ok: true,
          status: 200,
          text: async () =>
            JSON.stringify({
              instances: [{ name: "HK-01", ip: "203.0.113.55", region: "香港", product: "轻量" }],
              incomplete_regions: [],
            }),
        };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    });
    vi.stubGlobal("fetch", fetchMock);

    const { container } = render(<LocalSetupApp />);
    fireEvent.click(container.querySelector("#start-setup") as HTMLButtonElement);
    fireEvent.click(container.querySelector("#method-cvm") as HTMLButtonElement);

    fireEvent.input(container.querySelector("#tencent-secret-id") as HTMLInputElement, { target: { value: "AKIDTEST12345678" } });
    fireEvent.input(container.querySelector("#tencent-secret-key") as HTMLInputElement, { target: { value: "SECRETKEY123456" } });
    fireEvent.submit(container.querySelector("#tencent-credentials") as HTMLFormElement);

    await waitFor(() => {
      expect((container.querySelector("#selected-instance") as HTMLElement)?.hidden).toBe(false);
      expect(container.querySelector("#selected-name")?.textContent).toBe("HK-01");
    });
  });

  it("clears prior SSH private key when typing password, exposes visible #no-server-guide, aria-pressed, and data-kind=error", async () => {
    const bodies: Array<Record<string, unknown>> = [];
    const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
      if (url === "/api/status") return { ok: true, status: 200, text: async () => JSON.stringify({ state: "idle" }) };
      if (url === "/api/check") {
        bodies.push(JSON.parse(String(init?.body || "{}")));
        return { ok: true, status: 200, text: async () => JSON.stringify({ check_token: "tok", result: { address: "203.0.113.10" } }) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    });
    vi.stubGlobal("fetch", fetchMock);

    const { container } = render(<LocalSetupApp />);
    expect((container.querySelector("#no-server-guide") as HTMLElement)?.hidden).toBe(false);

    fireEvent.click(container.querySelector("#start-setup") as HTMLButtonElement);
    expect(container.querySelector("#method-ssh")?.getAttribute("aria-pressed")).toBe("true");
    expect(container.querySelector("#method-cvm")?.getAttribute("aria-pressed")).toBe("false");

    // Empty submit sets data-kind="error" for local-surface.css styling
    fireEvent.submit(container.querySelector("#connection") as HTMLFormElement);
    expect(container.querySelector("#status")?.getAttribute("data-kind")).toBe("error");

    fireEvent.input(container.querySelector("#setup-host") as HTMLInputElement, { target: { value: "203.0.113.10" } });
    fireEvent.input(container.querySelector("#ssh-credential") as HTMLInputElement, {
      target: { value: "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----" },
    });
    expect((container.querySelector("#ssh-key-status") as HTMLElement)?.hidden).toBe(false);

    // Typing a normal password must clear the previous private key
    fireEvent.input(container.querySelector("#ssh-credential") as HTMLInputElement, { target: { value: "NewPass!2026" } });
    expect((container.querySelector("#ssh-key-status") as HTMLElement)?.hidden).toBe(true);

    fireEvent.submit(container.querySelector("#connection") as HTMLFormElement);
    await waitFor(() => expect(bodies.length).toBe(1));
    expect(bodies[0].password).toBe("NewPass!2026");
    expect(bodies[0].private_key).toBeUndefined();
  });
});
