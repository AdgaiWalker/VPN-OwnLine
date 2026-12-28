import { cleanup, fireEvent, render, waitFor } from "@testing-library/preact";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ChangePasswordApp } from "../pages/ChangePasswordApp";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("ChangePasswordApp", () => {
  it("loads current user, hides back link when password change is required, and rejects weak passwords", async () => {
    const fetchMock = vi.fn(async (url: string) => {
      if (url === "/api/user") return { ok: true, status: 200, text: async () => JSON.stringify({ username: "ops_admin" }) };
      if (url === "/api/password/state") return { ok: true, status: 200, text: async () => JSON.stringify({ required: true }) };
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true }) };
    });
    vi.stubGlobal("fetch", fetchMock);
    Object.defineProperty(window, "isSecureContext", { value: true, configurable: true });

    const { container } = render(<ChangePasswordApp />);
    await waitFor(() => {
      expect(container.querySelector("#display-username")?.textContent).toBe("ops_admin");
    });
    const expectedBrand = document.documentElement.lang === "zh-CN" ? "长青" : "Evergreen";
    expect(container.querySelector(".brand-title")?.textContent).toBe(expectedBrand);
    expect((container.querySelector("#link-back") as HTMLElement)?.hidden).toBe(true);

    const cur = container.querySelector("#current") as HTMLInputElement;
    const nxt = container.querySelector("#next") as HTMLInputElement;
    const cfm = container.querySelector("#confirm") as HTMLInputElement;
    const form = container.querySelector("#form") as HTMLFormElement;

    fireEvent.input(cur, { target: { value: "OldStrong!Pass99" } });
    fireEvent.input(nxt, { target: { value: "password123456" } });
    fireEvent.input(cfm, { target: { value: "password123456" } });
    fireEvent.submit(form);

    await waitFor(() => {
      expect(container.querySelector("#status")?.textContent).toMatch(/弱口令|weak/i);
    });

    // Toggle password visibility
    const toggle = container.querySelector(".pw-toggle") as HTMLButtonElement;
    expect(cur.type).toBe("password");
    fireEvent.click(toggle);
    expect(cur.type).toBe("text");

    // Submit 6-char mixed password (minimum length lowered to 6)
    fireEvent.input(nxt, { target: { value: "Abc12!" } });
    fireEvent.input(cfm, { target: { value: "Abc12!" } });
    fireEvent.submit(form);

    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        "/api/password/change",
        expect.objectContaining({ method: "POST" }),
      );
    });
  });
});
