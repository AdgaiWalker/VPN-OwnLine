import { describe, expect, it, vi } from "vitest";
import {
  createImeGuard,
  createInputPin,
  createScrollPin,
  createUxTracker,
} from "../domain/ux";
import { loadSwrSnapshot, sanitizeSwrSnapshot, saveSwrSnapshot } from "../domain/swr";
import { HttpTransport } from "../transport";
import { detectLang, I18N, translate } from "../i18n";
import type { BootstrapPayload } from "../types";

describe("UX primitives (UxTracker, InputPin, ImeGuard, ScrollPin)", () => {
  it("tracks net_ms subtraction, recovery promotion, and zero resting beacons", () => {
    let t = 1000;
    const emitted: unknown[] = [];
    const ux = createUxTracker({ now: () => t, onEmit: (rec) => emitted.push(rec) });
    expect(ux.flushIfSignalled()).toBeNull();
    expect(emitted.length).toBe(0);

    ux.startEpisode("setup_server", { default_attempt: "ssh" });
    t += 200;
    ux.beginNetWait();
    t += 1500;
    ux.endNetWait("ssh_timeout");
    ux.recordTrigger("firewall_guide");
    t += 100;
    const rec = ux.finishEpisode("direct_hit");
    expect(rec?.outcome).toBe("recovered");
    expect(rec?.net_ms).toBe(1500);
    expect(rec?.ui_ms).toBe(300);
    expect(emitted.length).toBe(1);
  });

  it("pins dirty inputs, blocks 500ms WebKit ghost Enter, and preserves scrollTop", () => {
    const pin = createInputPin();
    const el = { value: "initial" };
    expect(pin.writeIfClean(el, "auto")).toBe(true);
    expect(el.value).toBe("auto");
    pin.markDirty(el);
    expect(pin.writeIfClean(el, "overwrite")).toBe(false);
    expect(el.value).toBe("auto");

    let t = 100;
    const ime = createImeGuard(() => t, 500);
    const inputEl = { tagName: "INPUT" };
    ime.markCompositionEnd(inputEl);
    t = 250;
    expect(ime.shouldBlockKeydown({ target: inputEl, key: "Enter" })).toBe(true);
    expect(ime.shouldBlockKeydown({ target: inputEl, key: "Enter" })).toBe(false);

    let st = 500;
    const scroll = createScrollPin(() => st, { edgeTolerancePx: 40, cooldownMs: 150 });
    const logBox = { scrollHeight: 1000, clientHeight: 200, scrollTop: 300 };
    scroll.markUserScroll(logBox);
    st = 550;
    scroll.preserve(logBox, () => {
      logBox.scrollHeight = 1200;
    }, { followBottom: true });
    expect(logBox.scrollTop).toBe(300);
  });
});

describe("HttpTransport.getBootstrap, SWR secret stripping, and i18n parity", () => {
  it("loads /api/bootstrap in 1 request and safely handles non-JSON 502 errors", async () => {
    const payload: BootstrapPayload = {
      ok: true,
      user: "admin",
      nodes: [{ name: "HK-01", host: "203.0.113.10", port: 443, role: "exit", type: "vless", enabled: true }],
      status: { ok: true },
      quota: { ok: true, watermarks: { warning: 50, tripped: 60 }, guards: [] },
      settings: { domain: "v.example.com", sub_token: "secret-tok", sub_url: "https://v.example.com/s/secret-tok" },
    };

    const fetchMock = vi.fn().mockResolvedValueOnce({
      ok: true,
      status: 200,
      text: async () => JSON.stringify(payload),
    });
    vi.stubGlobal("fetch", fetchMock);

    const transport = new HttpTransport();
    const res = await transport.getBootstrap();
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(res.nodes[0].name).toBe("HK-01");

    const sanitized = sanitizeSwrSnapshot(res, 1000);
    expect(JSON.stringify(sanitized)).not.toContain("secret-tok");

    const mem = new Map<string, string>();
    const store = {
      getItem: (k: string) => mem.get(k) ?? null,
      setItem: (k: string, v: string) => {
        mem.set(k, v);
      },
      removeItem: (k: string) => {
        mem.delete(k);
      },
    };
    expect(saveSwrSnapshot(res, store, 1000)).toBe(true);
    expect(loadSwrSnapshot(store, 2000)?.nodes.length).toBe(1);

    fetchMock.mockResolvedValueOnce({
      ok: false,
      status: 502,
      text: async () => "<html>Bad Gateway</html>",
    });
    await expect(transport.getBootstrap()).rejects.toThrow(/non-JSON response/);
    vi.unstubAllGlobals();
  });

  it("maintains strict en/zh i18n key parity", () => {
    expect(Object.keys(I18N.en).sort()).toEqual(Object.keys(I18N.zh).sort());
    expect(detectLang("zh-CN")).toBe("zh");
    expect(detectLang("en-US")).toBe("en");
    expect(translate("pw_title", "zh")).toBe("修改管理登录凭据");
  });
});
