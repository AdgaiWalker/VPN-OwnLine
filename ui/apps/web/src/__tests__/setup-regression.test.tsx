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

describe("账期和每日观测", () => {
  it("uses the actual package dates and shows estimates without pretending they are cloud totals", () => {
    loading.value = false;
    quota.value = { ok: true, guards: [{ name: "local", ip: "local", used_gb: 181.08, total_gb: 512, status: "normal" }] };
    traffic.value = {
      as_of: "2026-12-19",
      nodes: { local: { start: "2026-11-23", end: "2026-12-23", used_gb: 181.08, total_gb: 512 } },
      daily: [
        { date: "2026-12-17", gb: 0 },
        { date: "2026-12-18", gb: 0.35, source: "sysstat" },
        { date: "2026-12-19", gb: 4.6, source: "sysstat", baseline: true },
      ],
    };
    const { container } = render(<QuotaBanner />);
    expect(container.textContent).toContain("181.1");
    expect(container.textContent).toContain("账期 11 月 23 日至 12 月 23 日");
    expect(container.textContent).toContain("6.7 GB");
    expect(container.textContent).toContain("4 天");
    expect(container.textContent).toContain("今日约 4.60 GB");
    expect(container.textContent).toContain("2 天本机出站估算");
    expect(container.querySelector(".heat-missing")).toBeTruthy();
    expect(container.querySelector(".heat-level-0")).toBeTruthy();
    expect(container.querySelector(".heat-level-4")).toBeTruthy();
  });

  it("keeps first readings distinct from a zero day and missing days", () => {
    loading.value = false;
    quota.value = { ok: true, guards: [{ name: "local", ip: "local", used_gb: 181.08, total_gb: 512, status: "normal" }] };
    traffic.value = { as_of: "2026-12-19", daily: [{ date: "2026-12-19", gb: 0, baseline: true }] };
    const { container } = render(<QuotaBanner />);
    expect(container.textContent).toContain("已记录起始读数");
    expect(container.querySelector(".heat-pending")).toBeTruthy();
    expect(container.querySelector(".heat-level-0")).toBeNull();
    expect(container.querySelector(".heat-missing")).toBeTruthy();
  });

  it("renders positive-GB partial days in color instead of hiding them as empty baselines", () => {
    loading.value = false;
    quota.value = { ok: true, guards: [{ name: "local", ip: "local", used_gb: 14.5, total_gb: 512, status: "normal" }] };
    traffic.value = {
      as_of: "2026-12-29",
      daily: [
        { date: "2026-12-19", gb: 0, baseline: true },
        { date: "2026-12-29", gb: 1.11, baseline: true, source: "mixed" },
      ],
    };
    const { container } = render(<QuotaBanner />);
    expect(container.querySelector(".heat-pending")).toBeTruthy();
    expect(container.querySelector(".heat-level-4")).toBeTruthy();
    expect(container.textContent).toContain("今日 1.11 GB（部分时段）");
    expect(container.textContent).not.toContain("已记录起始读数");
  });
});
