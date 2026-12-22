import { cleanup, fireEvent, render, waitFor } from "@testing-library/preact";
import { afterEach, describe, expect, it, vi } from "vitest";
import { hasSSHPrivateKeyHeader } from "@ownline/core-sdk";
import { LocalSetupApp } from "../pages/LocalSetupApp";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("LocalSetupApp", () => {
  it("transitions from experience preview to SSH form, handles fingerprint trust, and confirms install", async () => {
    let checkCalls = 0;
    const fetchMock = vi.fn(async (url: string, _init?: RequestInit) => {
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
    const cred = container.querySelector("#ssh-credential") as HTMLTextAreaElement;
    expect(cred.tagName).toBe("TEXTAREA");
    fireEvent.input(host, { target: { value: "203.0.113.10" } });
    fireEvent.input(cred, { target: { value: "RootPass!2026" } });
    fireEvent.submit(container.querySelector("#connection") as HTMLFormElement);

    await waitFor(() => {
      expect((container.querySelector("#fingerprint") as HTMLElement)?.hidden).toBe(false);
    });
    expect(container.querySelector("#fingerprint-target")?.textContent).toBe("root@203.0.113.10:22");
    expect(container.querySelector("#fingerprint-key-type")).toBeNull();

    fireEvent.click(container.querySelector("#trust-host") as HTMLButtonElement);
    await waitFor(() => {
      expect((container.querySelector("#confirmation") as HTMLElement)?.hidden).toBe(false);
      expect(container.querySelector("#target")?.textContent).toContain("203.0.113.10");
    });

    const checks = fetchMock.mock.calls.filter(([url]) => url === "/api/check");
    expect(JSON.parse(String(checks[1][1]?.body)).fingerprint).toBe("SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA");
    fireEvent.click(container.querySelector("#install") as HTMLButtonElement);
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        "/api/install",
        expect.objectContaining({ method: "POST", body: JSON.stringify({ check_token: "tok-123", confirm: true }) }),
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
    fireEvent.input(container.querySelector("#ssh-credential") as HTMLTextAreaElement, {
      target: { value: "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----" },
    });
    expect((container.querySelector("#ssh-key-status") as HTMLElement)?.hidden).toBe(false);

    // Typing a normal password must clear the previous private key
    fireEvent.input(container.querySelector("#ssh-credential") as HTMLTextAreaElement, { target: { value: "NewPass!2026" } });
    expect((container.querySelector("#ssh-key-status") as HTMLElement)?.hidden).toBe(true);

    fireEvent.submit(container.querySelector("#connection") as HTMLFormElement);
    await waitFor(() => expect(bodies.length).toBe(1));
    expect(bodies[0].password).toBe("NewPass!2026");
    expect(bodies[0].private_key).toBeUndefined();
  });

  it("renders multiline masked textarea preserving newlines and rejects newline-stripped keys", async () => {
    const bodies: Array<Record<string, unknown>> = [];
    const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
      if (url === "/api/status") return { ok: true, status: 200, text: async () => JSON.stringify({ state: "idle" }) };
      if (url === "/api/check") {
        bodies.push(JSON.parse(String(init?.body || "{}")));
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({ check_token: "tok-pem", result: { username: "ubuntu", address: "203.0.113.10", ssh_port: 2222 } }),
        };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    });
    vi.stubGlobal("fetch", fetchMock);

    const strippedKey = "-----BEGIN OPENSSH PRIVATE KEY-----b3BlbnNzaC1rZXktdjE=-----END OPENSSH PRIVATE KEY-----";
    const multilineKey = "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjE=\n-----END OPENSSH PRIVATE KEY-----";
    expect(hasSSHPrivateKeyHeader(strippedKey)).toBe(false);
    expect(hasSSHPrivateKeyHeader(multilineKey)).toBe(true);
    expect(hasSSHPrivateKeyHeader(multilineKey.replace(/\n/g, "\r\n"))).toBe(true);

    const { container } = render(<LocalSetupApp />);
    expect(container.querySelector("#preview-subtitle")?.textContent).toContain("云服务器");
    expect(container.querySelector("#start-setup")?.textContent).toContain("连接我的服务器");

    fireEvent.click(container.querySelector("#start-setup") as HTMLButtonElement);
    const host = container.querySelector("#setup-host") as HTMLInputElement;
    const cred = container.querySelector("#ssh-credential") as HTMLTextAreaElement;
    const toggle = container.querySelector("#connection .pw-toggle") as HTMLButtonElement;

    expect(cred.tagName).toBe("TEXTAREA");
    expect(cred.classList.contains("secret-masked")).toBe(true);
    expect(toggle.getAttribute("aria-pressed")).toBe("false");
    fireEvent.click(toggle);
    expect(cred.classList.contains("secret-masked")).toBe(false);
    expect(toggle.getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(toggle);
    expect(cred.classList.contains("secret-masked")).toBe(true);

    fireEvent.input(host, { target: { value: "ubuntu@203.0.113.10:2222" } });
    expect(host.value).toBe("ubuntu@203.0.113.10:2222");
    expect(container.querySelector("#setup-host-hint")?.textContent).toContain("ubuntu@IP");

    fireEvent.input(cred, { target: { value: strippedKey } });
    expect((container.querySelector("#ssh-key-status") as HTMLElement)?.hidden).toBe(true);
    fireEvent.submit(container.querySelector("#connection") as HTMLFormElement);
    expect(container.querySelector("#status")?.textContent).toContain("缺少换行符");
    expect(bodies).toHaveLength(0);

    fireEvent.input(cred, { target: { value: multilineKey } });
    expect((container.querySelector("#ssh-key-status") as HTMLElement)?.hidden).toBe(false);
    fireEvent.submit(container.querySelector("#connection") as HTMLFormElement);

    await waitFor(() => expect(bodies).toHaveLength(1));
    expect(bodies[0].username).toBe("ubuntu");
    expect(bodies[0].ssh_port).toBe(2222);
    expect(bodies[0].private_key).toBe(multilineKey);
    expect(String(bodies[0].private_key)).toContain("\n");

    await waitFor(() => expect((container.querySelector("#confirmation") as HTMLElement)?.hidden).toBe(false));
    const scope = container.querySelector("#install-scope")?.textContent || "";
    expect(scope).toContain("22/80/443/8443 TCP");
    expect(scope).toContain("443 UDP");
    expect(scope).toContain("sslip.io");
  });

  it("displays host_key_type and user@host:port on fingerprint modal and disables buttons when stopped", async () => {
    const fetchMock = vi.fn(async (url: string) => {
      if (url === "/api/status") return { ok: true, status: 200, text: async () => JSON.stringify({ state: "idle" }) };
      if (url === "/api/check") {
        return {
          ok: false,
          status: 409,
          text: async () =>
            JSON.stringify({
              code: "HOST_KEY_CONFIRMATION",
              fingerprint: "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
              host_key_type: "ecdsa-sha2-nistp256",
              message: "首次连接请确认指纹",
            }),
        };
      }
      if (url === "/api/quit") return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true }) };
      return { ok: true, status: 200, text: async () => "{}" };
    });
    vi.stubGlobal("fetch", fetchMock);

    const { container } = render(<LocalSetupApp />);
    fireEvent.click(container.querySelector("#start-setup") as HTMLButtonElement);
    fireEvent.input(container.querySelector("#setup-host") as HTMLInputElement, { target: { value: "ubuntu@203.0.113.10:2222" } });
    fireEvent.input(container.querySelector("#ssh-credential") as HTMLTextAreaElement, { target: { value: "RootPass!2026" } });
    fireEvent.submit(container.querySelector("#connection") as HTMLFormElement);

    await waitFor(() => expect((container.querySelector("#fingerprint") as HTMLElement)?.hidden).toBe(false));
    expect(container.querySelector("#fingerprint-target")?.textContent).toBe("ubuntu@203.0.113.10:2222");
    expect(container.querySelector("#fingerprint-key-type")?.textContent).toContain("ECDSA");
    expect(container.querySelector("#fingerprint")?.textContent).toContain("ssh-keyscan");

    fireEvent.click(container.querySelector("#quit") as HTMLButtonElement);
    await waitFor(() => expect(container.querySelector("#stopped-title")?.textContent).toBe("本地向导服务已关闭"));
    expect(container.querySelector("#header-stage-label")?.textContent).toBe("服务已关闭");
    const checkUpdateBtn = container.querySelector("#check-update") as HTMLButtonElement;
    const quitBtn = container.querySelector("#quit") as HTMLButtonElement;
    expect(checkUpdateBtn.hidden).toBe(true);
    expect(checkUpdateBtn.disabled).toBe(true);
    expect(quitBtn.hidden).toBe(true);
    expect(quitBtn.disabled).toBe(true);
  });

  it("avoids duplicating cleanup stage label and labels total elapsed time", async () => {
    const fetchMock = vi.fn(async (url: string) => ({
      ok: true,
      status: 200,
      text: async () =>
        JSON.stringify(
          url === "/api/status"
            ? {
                state: "done",
                stage: "cleanup",
                stage_label: "清理临时安装文件",
                elapsed_seconds: 256,
                stages: [{ label: "清理临时安装文件", state: "done", elapsed_seconds: 2 }],
                delivery: { dashboard_url: "https://example.invalid/", https_ok: true, login_ok: true, subscription_ok: true, can_collect: true },
              }
            : { ok: true },
        ),
    }));
    vi.stubGlobal("fetch", fetchMock);

    const { container } = render(<LocalSetupApp />);
    await waitFor(() => expect(container.querySelector("#progress-title")?.textContent).toBe("安装已完成"));
    expect((container.querySelector("#progress-summary") as HTMLElement)?.hidden).toBe(true);
    expect(container.querySelector("#progress-stage")?.textContent).toBe("已完成阶段：清理临时安装文件");
    expect(container.querySelector("#progress-time")?.textContent).toBe("总耗时 4 分 16 秒");
  });
});


it("renders clickable dashboard link, username, initial password, and reverify action without extra popup", async () => {
  const fetchMock = vi.fn(async (url: string) => ({
    ok: true,
    status: 200,
    text: async () =>
      JSON.stringify(
        url === "/api/delivery/verify"
          ? {
              state: "done",
              delivery: {
                dashboard_url: "https://example.invalid/",
                username: "admin",
                initial_password: "InitOnce-Password-2026",
                https_ok: true,
                login_ok: true,
                subscription_ok: true,
                can_collect: true,
              },
            }
          : {
              state: "attention",
              delivery: {
                can_collect: true,
                temp_password: "must-not-render",
                password: "must-not-render",
                username: "admin",
                initial_password: "InitOnce-Password-2026",
                dashboard_url: "https://example.invalid/",
                https_ok: false,
              },
            },
      ),
  }));
  vi.stubGlobal("fetch", fetchMock);
  const { container } = render(<LocalSetupApp />);
  await waitFor(() => expect(container.querySelector("#progress-title")?.textContent).toContain("需要核对"));
  expect((container.querySelector("#dashboard") as HTMLAnchorElement)?.href).toBe("https://example.invalid/");
  expect((container.querySelector("#dashboard-url-link") as HTMLAnchorElement)?.href).toBe("https://example.invalid/");
  expect(container.querySelector("#delivery-username")?.textContent).toBe("admin");
  expect(container.querySelector("#delivery-password")?.textContent).toBe("InitOnce-Password-2026");
  expect(container.querySelector("#reveal")).toBeNull();
  expect(container.textContent).not.toContain("must-not-render");

  fireEvent.click(container.querySelector("#toggle-initial-password") as HTMLButtonElement);
  expect(container.querySelector("#delivery-password")?.textContent).not.toContain("InitOnce-Password-2026");

  fireEvent.click(container.querySelector("#reverify") as HTMLButtonElement);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledWith("/api/delivery/verify", expect.objectContaining({ method: "POST" })));
  await waitFor(() => expect(container.querySelector("#progress-title")?.textContent).toBe("安装已完成"));
  expect(container.querySelector("#reverify")).toBeNull();
});

it("keeps a usable manual receipt link when an older daemon omits initial_password", async () => {
  const fetchMock = vi.fn(async (url: string) => ({
    ok: true,
    status: 200,
    text: async () =>
      JSON.stringify(
        url === "/api/status"
          ? {
              state: "attention",
              delivery: {
                can_collect: true,
                temp_password: "must-not-render",
                password: "must-not-render",
                dashboard_url: "https://example.invalid/",
                https_ok: false,
              },
            }
          : {
              ok: true,
              browser_opened: false,
              receipt_url: "http://127.0.0.1:63837/approval#id1.proof1",
              message: "请点击下方链接在本机查看账号与初始密码。",
            },
      ),
  }));
  vi.stubGlobal("fetch", fetchMock);
  const { container } = render(<LocalSetupApp />);
  await waitFor(() => expect(container.querySelector("#progress-title")?.textContent).toContain("需要核对"));
  expect(container.querySelector("#dashboard")).not.toBeNull();
  expect(container.textContent).not.toContain("must-not-render");
  fireEvent.click(container.querySelector("#reveal") as HTMLButtonElement);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledWith("/api/delivery/open", expect.objectContaining({ method: "POST" })));
  await waitFor(() => expect(container.querySelector("#delivery-notice")?.textContent).toContain("点击下方链接"));
  expect((container.querySelector("#receipt-link") as HTMLAnchorElement)?.href).toBe("http://127.0.0.1:63837/approval#id1.proof1");
});

it("displays local AI skill registration status in footer and toggles remove/setup", async () => {
  let registered = true;
  const fetchMock = vi.fn(async (url: string) => {
    if (url === "/api/status") return { ok: true, status: 200, text: async () => JSON.stringify({ state: "idle" }) };
    if (url === "/api/skill/status") {
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, registered, managed_count: registered ? 2 : 0 }) };
    }
    if (url === "/api/skill/remove") {
      registered = false;
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, registered: false, managed_count: 0 }) };
    }
    if (url === "/api/skill/setup") {
      registered = true;
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, registered: true, managed_count: 2 }) };
    }
    return { ok: true, status: 200, text: async () => "{}" };
  });
  vi.stubGlobal("fetch", fetchMock);

  const { container } = render(<LocalSetupApp />);
  await waitFor(() => expect(container.querySelector("#skill-status")?.textContent).toContain("已接入本机 AI（2）"));

  fireEvent.click(container.querySelector("#skill-toggle") as HTMLButtonElement);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledWith("/api/skill/remove", expect.objectContaining({ method: "POST" })));
  await waitFor(() => expect(container.querySelector("#skill-toggle")?.textContent).toBe("接入本机 AI"));

  fireEvent.click(container.querySelector("#skill-toggle") as HTMLButtonElement);
  await waitFor(() => expect(fetchMock).toHaveBeenCalledWith("/api/skill/setup", expect.objectContaining({ method: "POST" })));
  await waitFor(() => expect(container.querySelector("#skill-status")?.textContent).toContain("已接入本机 AI（2）"));
});
