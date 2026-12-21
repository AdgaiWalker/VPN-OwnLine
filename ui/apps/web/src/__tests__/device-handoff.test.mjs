import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it, vi } from "vitest";

// Exercise the same isolated landing page embedded in ownlined. All mobile
// events here are synthetic, including the simulated Shadowrocket fetch.
const source = readFileSync(resolve(process.cwd(), "../go/internal/httpapi/device_join.html"), "utf8");
const script = source.match(/<script [^>]+>([\s\S]*?)<\/script>/)[1];
const id = "a".repeat(32);
const grant = "b".repeat(64);

function mount(hash, handler) {
  const page = document.implementation.createHTMLDocument();
  page.body.innerHTML = source.match(/<body>([\s\S]*?)<script/)[1];
  const replaceState = vi.fn();
  const calls = [];
  const fetch = vi.fn(async (path, opts) => {
    const body = JSON.parse(opts.body);
    calls.push({path, body});
    const data = handler(path, body);
    return {ok:data.ok, json:async () => data};
  });
  Function("document", "location", "history", "fetch", script)(
    page, {hash, pathname:"/s/device/join"}, {replaceState}, fetch,
  );
  return { el:key => page.getElementById(key), replaceState, calls };
}

describe("iPhone handoff page", () => {
  it("keeps the grant out of history and requires all acknowledgements and the observed exit", async () => {
    const evidence = { ok:true, import_url:"shadowrocket://add/sub://synthetic", subscription_fetched:false };
    let match = false;
    const {el,replaceState,calls}=mount("#"+id+"."+grant, (path,body) => {
      if (path.endsWith("/acknowledge")) evidence[body.step+"_confirmed_at"]=123;
      if (path.endsWith("/challenge")) return {ok:true,challenge:"challenge-marker"};
      if (path.endsWith("/prove")) return match ? {ok:true,egress_verified:true} : {ok:false,error:"出口未匹配"};
      return {...evidence};
    });
    expect(replaceState).toHaveBeenCalledWith(null,"","/s/device/join#"+id);
    expect(calls).toHaveLength(0);
    await el("claim").onclick();
    expect(calls[0].body).toEqual({device_id:id,grant});
    expect(el("link").getAttribute("href")).toBe(evidence.import_url);
    expect(el("permission").disabled).toBe(true);
    expect(el("probe").disabled).toBe(true);
    await el("import").onchange();
    expect(el("note").textContent).toContain("尚未检测到");
    expect(calls.some(c => c.path.endsWith("acknowledge"))).toBe(false);
    evidence.subscription_fetched=true;
    for (const step of ["import","permission","tunnel"]) {
      expect(el(step).disabled).toBe(false);
      await el(step).onchange();
      expect(el(step).checked).toBe(true);
    }
    expect(el("probe").disabled).toBe(false);
    await el("probe").onclick();
    expect(el("title").textContent).toContain("仍待验证");
    expect(el("note").textContent).toContain("出口未匹配");
    match=true;
    await el("probe").onclick();
    expect(el("title").textContent).toContain("验证通过");
    expect(calls.at(-1).body).toEqual({device_id:id,challenge:"challenge-marker"});
    expect(calls.slice(1).every(c=>!c.body.grant)).toBe(true);
  });

  it("resumes only via the same browser session and never redeems a missing grant", async () => {
    const {el,calls}=mount("#"+id, () => ({ok:false,error:"配对失效"}));
    await vi.waitFor(() => expect(el("note").textContent).toContain("配对失效"));
    expect(calls).toEqual([{path:"/s/device/resume",body:{device_id:id}}]);
    expect(el("next").hidden).toBe(true);
    expect(el("link").hasAttribute("href")).toBe(false);
  });

  it("keeps the page inert on a malformed scan", () => {
    const {el,calls}=mount("#unexpected", () => ({ok:true}));
    expect(el("claim").hidden).toBe(true);
    expect(calls).toHaveLength(0);
  });
});
