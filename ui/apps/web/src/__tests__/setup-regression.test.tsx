import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, waitFor } from "@testing-library/preact";
import { SetupView } from "../dashboard/SetupView";
import { Modals } from "../dashboard/Modals";
import { QuotaBanner } from "../dashboard/QuotaBanner";
import { activeModal, loading, quota, traffic } from "../dashboard/state";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  activeModal.value = null;
  traffic.value = {};
});

function form() {
  const view = render(<><SetupView /><Modals /></>);
  const field = (id: string, value: string) => fireEvent.input(view.container.querySelector(id)!, { target: { value } });
  field("#setup-host", "192.0.2.10");
  return { ...view, field };
}

describe("面板接入与敏感操作", () => {
  it("uses the exit role and retries only after the host fingerprint is confirmed", async () => {
    const calls: Array<Record<string, string>> = [];
    vi.stubGlobal("fetch", vi.fn(async (_: string, opts: RequestInit) => {
      calls.push(JSON.parse(String(opts.body)));
      return calls.length === 1
        ? Response.json({ code: "HOST_KEY_CONFIRMATION", fingerprint: "SHA256:example" }, { status: 409 })
        : Response.json({ ok: true });
    }));
    const { container, field, getByText } = form();
    field("#setup-password", "mock");
    fireEvent.submit(container.querySelector("#direct-setup-form")!);
    await waitFor(() => expect(container.textContent).toContain("SHA256:example"));
    expect(calls).toHaveLength(1);
    expect(calls[0].role).toBe("exit");
    fireEvent.click(getByText("指纹一致，继续部署"));
    await waitFor(() => expect(calls).toHaveLength(2));
    expect(calls[1].fingerprint).toBe("SHA256:example");
  });

  it("requires two matching inputs and a separate confirmation before cloud reset", async () => {
    const calls: Array<Record<string, unknown>> = [];
    vi.stubGlobal("fetch", vi.fn(async (_: string, opts: RequestInit) => {
      calls.push(JSON.parse(String(opts.body)));
      return Response.json({ ok: true });
    }));
    const { container, field, getByText } = form();
    const submit = () => fireEvent.submit(container.querySelector("#cloud-reset-form")!);
    field("#setup-password", "unrelated");
    submit();
    expect(activeModal.value).toBeNull();
    field("#reset-new-password", "example-value");
    field("#reset-repeat-password", "mismatch");
    submit();
    expect(activeModal.value).toBeNull();
    field("#reset-repeat-password", "example-value");
    submit();
    expect(calls).toHaveLength(0);
    expect((container.querySelector("#reset-new-password") as HTMLInputElement).value).toBe("");
    fireEvent.click(getByText("确认重置密码"));
    await waitFor(() => expect(calls).toEqual([{ host: "192.0.2.10", confirm: true, password: "example-value" }]));
    expect(container.textContent).not.toContain("example-value");
  });

  it("labels local estimates separately from quota, including observed zero days", () => {
    loading.value = false;
    quota.value = { ok: false, guards: [] };
    traffic.value = { daily_source: "local_tx", daily: [{ gb: 0 }] };
    const { container } = render(<QuotaBanner />);
    expect(container.textContent).toContain("本机网卡");
    expect(container.textContent).toContain("日均 0.0 GB");
    expect(container.textContent).not.toContain("熔断阈值");
  });
});
