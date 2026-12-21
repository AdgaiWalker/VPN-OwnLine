import { cleanup, fireEvent, render, waitFor } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DashboardApp } from "../pages/DashboardApp";
import { DevicePairing } from "../dashboard/DevicePairing";
import { activeModal, nodes, scene } from "../dashboard/state";

const deviceId = "a".repeat(32);
const now = Math.floor(Date.now() / 1000);
const device = {
  device_id: deviceId, node: "本机出口", route_available: true,
  phase: "pairing_created", expires_at: now + 300, egress_verified: false,
};
const ok = (data: unknown) => new Response(JSON.stringify(data), { headers: { "Content-Type": "application/json" } });

describe("Device pairing", () => {
  beforeEach(() => {
    location.hash = "";
    activeModal.value = null;
    scene.value = "dashboard";
    nodes.value = [];
  });
  afterEach(() => {
    cleanup();
    history.replaceState({}, "", "/");
    vi.unstubAllGlobals();
  });

  it("creates an explicit pairing, shows only its QR, then asks before revoking", async () => {
    const writes: Array<{path: string; body: Record<string, unknown>}> = [];
    let paired = false;
    vi.stubGlobal("fetch", vi.fn(async (url: string, init: RequestInit) => {
      if (init?.method === "POST") writes.push({path: url, body: JSON.parse(String(init.body))});
      switch (url) {
        case "/api/devices": return ok({devices: paired ? [device] : []});
        case "/api/devices/pair": paired = true; return ok(device);
        case "/api/devices/code": return ok({image: "data:image/png;base64,iVBORplaceholder"});
        case "/api/devices/revoke": paired = false; return ok({ok:true});
        default: throw new Error("unknown route");
      }
    }));
    const { getByText, getByAltText, queryByAltText } = render(<DevicePairing />);
    const make = getByText("创建一次性配对码") as HTMLButtonElement;
    await waitFor(() => expect(make.disabled).toBe(false));
    expect(writes).toHaveLength(0);
    fireEvent.click(make);
    await waitFor(() => expect(getByAltText("限时 iPhone 配对二维码")).toBeTruthy());
    expect(writes.map(w => w.path)).toEqual(["/api/devices/pair", "/api/devices/code"]);
    expect(writes[0].body.confirm).toBe(true);
    expect(writes[0].body.job_id).toBeTruthy();
    expect(writes[1].body).toEqual({device_id: deviceId});
    fireEvent.click(getByText("撤销设备订阅"));
    expect(writes).toHaveLength(2);
    fireEvent.click(getByText("确认撤销"));
    await waitFor(() => expect(queryByAltText("限时 iPhone 配对二维码")).toBeNull());
    expect(writes[2]).toEqual({path: "/api/devices/revoke", body:{device_id:deviceId,confirm:true}});
  });

  it("opens an agent-selected device without putting subscription material in a request or the DOM", async () => {
    const calls:string[]=[];
    history.replaceState({}, "", "/#device=" + deviceId);
    vi.stubGlobal("fetch", vi.fn(async (url:string) => {
      calls.push(url);
      if (url==="/api/bootstrap") return ok({ok:true,nodes:[],settings:{sub_url:"https://example.invalid/s/fixture-marker"}});
      if (url==="/api/devices") return ok({devices:[{...device, phase:"subscription_fetched",subscription_fetched:true,import_confirmed_at:now}]});
      return ok({ok:true});
    }));
    const {container}=render(<DashboardApp />);
    await waitFor(() => expect(container.textContent).toContain("已获取订阅，出口待验证"),{timeout:4000});
    expect(location.hash).toBe("");
    expect(container.textContent).toContain("已拉取");
    expect(container.textContent).toContain("待验证");
    expect(container.textContent).not.toContain("待用户确认");
    expect(container.textContent).not.toContain("浏览器出口已验证");
    expect(container.innerHTML).not.toContain("fixture-marker");
    expect(calls.some(url => url.includes("fixture-marker") || url==="/api/devices/code")).toBe(false);
  });

  it("does not present stale, partial or missing verification as a current connection", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => ok({devices:[{
      ...device,phase:"egress_verified",egress_verified:true,verified_at:now-500,verified_until:now-200,
      client_confirmed:true,subscription_fetched:true,permission_confirmed_at:now-530,tunnel_confirmed_at:now-526,
    }]})));
    const {container}=render(<DevicePairing initialId={deviceId}/>);
    await waitFor(() => expect(container.textContent).toContain("出口待验证"));
    expect(container.textContent).not.toContain("浏览器出口已验证");
  });

  it("handles an older panel without issuing a mutation", async () => {
    const mock = vi.fn(async () => new Response("{}",{status:404}));
    vi.stubGlobal("fetch", mock);
    const {container}=render(<DevicePairing initialId={deviceId}/>);
    await waitFor(() => expect(container.textContent).toContain("无法读取设备状态"));
    expect(mock).toHaveBeenCalledTimes(1);
  });
});
