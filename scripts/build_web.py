#!/usr/bin/env python3
"""Synthesizes web/index.html, web/local-setup.html, and web/local-vault.html from web/src/."""
import json, os, sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SRC_DIR = os.path.join(ROOT, "web", "src")
TARGET = os.path.join(ROOT, "web", "index.html")
ONBOARDING_PATH = os.path.join(SRC_DIR, "data", "onboarding.json")


def read_file(p) -> str:
    with open(p, encoding="utf-8") as f:
        return f.read()


def _e(v: object) -> str:
    return str(v or "").replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace('"', "&quot;").replace("'", "&#x27;")


def _ext_link(url: object, label: object) -> str:
    raw = str(url or "").strip()
    if not raw.startswith("https://"):
        raise ValueError(f"onboarding resource url must use https://: {raw!r}")
    return f'<a href="{_e(raw)}" target="_blank" rel="noopener noreferrer">{_e(label)}</a>'


def onboarding_fragments() -> dict[str, str]:
    d = json.loads(read_file(ONBOARDING_PATH))
    chk, pnote = _e(d["checked_at"]), _e(d["price_note"])
    vps = "".join(f'<li>{_ext_link(i["url"], i["name"])}：{_e(i["cost_range"])}；{_e(i["note"])}</li>' for i in d["vps_options"])
    req, topo, isp, dom = d["server_requirements"], d["topology_advice"], d["webshare_isp"], d["custom_domain"]
    ports, fmts = _e("、".join(req["ports"])), " ".join(f"<code>{_e(f)}</code>" for f in isp["paste_formats"])
    dlink = f'{_ext_link(dom["url"], dom["registrar"])}（{_e(dom["cost_range"])}，{_e(dom["note"])}）'
    lh_u, cam_u = "https://console.cloud.tencent.com/lighthouse/", "https://console.cloud.tencent.com/cam/user/userList"
    return {
        "<!-- {{LOCAL_NO_SERVER_GUIDE}} -->": f'<details id="no-server-guide" class="guide-disclosure"><summary>还没有服务器？查看 0~99 元/年选型与必开端口</summary><div class="guide-body"><ul class="guide-list">{vps}</ul><p><strong>系统与端口：</strong>{_e(req["os"])}；在云防火墙放行 {ports}。</p><p><strong>单机 vs 中转：</strong>{_e(topo["single_node"])}<br>{_e(topo["relay_pair"])}</p><p><strong>家宽与自定义域名：</strong>防 AI 封控可选 {_ext_link(isp["url"], isp["name"])}（{_e(isp["cost_range"])}）；{_e(dom["default_behavior"])} 如需自有域名可选 {dlink}。</p><p class="field-note">核实日期：{chk} · {pnote}</p></div></details>',
        "{{AGENT_BRIEF}}": _e(d["agent_brief"]),
        "<!-- {{VAULT_WEBSHARE_GUIDE}} -->": f'<details id="vault-webshare-guide" class="guide-disclosure"><summary>如何获取 Webshare 静态住宅代理？</summary><div class="guide-body"><p>{_ext_link(isp["url"], "打开 Webshare 官网")}（{_e(isp["cost_range"])}）：{_e(isp["select_hint"])}</p><p><strong>可直接粘贴的格式：</strong>{fmts}</p><p class="field-note">核实日期：{chk} · {pnote}</p></div></details>',
        "<!-- {{PANEL_ONBOARDING_GUIDE}} -->": f'<details class="inner" id="panel-onboarding-guide" name="setup-ssh-help"><summary>还没有服务器或想看选型与可选域名？</summary><div class="guide-body small muted"><ul class="guide-list">{vps}</ul><p><b>系统与端口：</b>{_e(req["os"])}；放行 {ports}。</p><p><b>方案参考：</b>{_e(topo["single_node"])} {_e(topo["relay_pair"])}</p><p><b>自定义域名（可选）：</b>{_e(dom["default_behavior"])} 可选 {dlink}。</p><p class="guide-footnote">核实日期：{chk} · {pnote}</p></div></details>',
        "<!-- {{PANEL_TC_CAM_GUIDE}} -->": f'<p class="small">{_ext_link(lh_u, "腾讯云轻量控制台")} · {_ext_link(cam_u, "CAM 只读子账号管理")} · <span class="muted">{_e(d["tencent_cam_note"])}</span></p>',
        "<!-- {{LOCAL_TC_CAM_GUIDE}} -->": f'<p class="field-note">{_ext_link(lh_u, "腾讯云控制台")} · {_ext_link(cam_u, "新建只读 CAM 密钥")}：{_e(d["tencent_cam_note"])}</p>',
    }


def apply_fragments(content: str, fragments: dict[str, str]) -> str:
    for k, v in fragments.items():
        if k in content:
            content = content.replace(k, v)
    return content


def _gather(sub: str, ext: str, sep: str) -> str:
    d = os.path.join(SRC_DIR, sub)
    return sep.join(read_file(os.path.join(d, f)).rstrip() for f in sorted(os.listdir(d)) if f.endswith(f".{ext}") and not f.startswith("local-"))


def build(fragments: dict[str, str] | None = None) -> str:
    frags = onboarding_fragments() if fragments is None else fragments
    out = read_file(os.path.join(SRC_DIR, "template.html"))
    return out.replace("/* {{STYLE}} */", _gather("css", "css", "\n")).replace("<!-- {{BODY}} -->", apply_fragments(_gather("html", "html", "\n"), frags)).replace("/* {{SCRIPT}} */", _gather("js", "js", "\n\n"))


def _build_local(html_name: str, js_name: str, local_css: str, frags: dict[str, str]) -> str:
    page = apply_fragments(read_file(os.path.join(SRC_DIR, "html", html_name)), frags)
    scripts = read_file(os.path.join(SRC_DIR, "js", "00-setup-input.js")) + "\n" + read_file(os.path.join(SRC_DIR, "js", js_name))
    return page.replace("/* {{STYLE}} */", local_css).replace("/* {{SCRIPT}} */", scripts)


def main():
    frags, local_css = onboarding_fragments(), read_file(os.path.join(SRC_DIR, "css", "local-setup.css"))
    outputs = {
        TARGET: build(frags),
        os.path.join(ROOT, "web", "local-setup.html"): _build_local("local-setup.html", "local-setup.js", local_css, frags),
        os.path.join(ROOT, "web", "local-vault.html"): _build_local("local-vault.html", "local-vault.js", local_css, frags),
    }
    if "--check" in sys.argv:
        for target, synth in outputs.items():
            if not os.path.isfile(target) or read_file(target) != synth:
                print(f"Error: {target} is out of sync with web/src/."); sys.exit(1)
        print("OK: web/index.html is up to date with web/src/."); sys.exit(0)
    for target, synth in outputs.items():
        with open(target, "w", encoding="utf-8") as f: f.write(synth)
        print(f"Synthesized {target}")


if __name__ == "__main__":
    main()
