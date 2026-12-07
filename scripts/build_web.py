#!/usr/bin/env python3
"""Synthesizes web/index.html, web/local-setup.html, and web/local-vault.html from web/src/."""
import html
import json
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SRC_DIR = ROOT / "web" / "src"
TARGET = ROOT / "web" / "index.html"
ONBOARDING_PATH = SRC_DIR / "data" / "onboarding.json"


def read_file(p: Path) -> str:
    return p.read_text(encoding="utf-8")


def _e(value: object) -> str:
    return html.escape(str(value or ""), quote=True)


def _official_href(url: object) -> str:
    raw = str(url or "").strip()
    if not raw.startswith("https://"):
        raise ValueError(f"onboarding resource url must use https://: {raw!r}")
    return _e(raw)


def _ext_link(url: object, label: object) -> str:
    return f'<a href="{_official_href(url)}" target="_blank" rel="noopener noreferrer">{_e(label)}</a>'


def onboarding_fragments() -> dict[str, str]:
    data = json.loads(read_file(ONBOARDING_PATH))
    checked, price_note = _e(data["checked_at"]), _e(data["price_note"])
    vps_items = "".join(
        f'<li>{_ext_link(i["url"], i["name"])}：{_e(i["cost_range"])}；{_e(i["note"])}</li>'
        for i in data["vps_options"]
    )
    req, topo, isp, dom = data["server_requirements"], data["topology_advice"], data["webshare_isp"], data["custom_domain"]
    ports_text = _e("、".join(req["ports"]))
    isp_formats = " ".join(f"<code>{_e(fmt)}</code>" for fmt in isp["paste_formats"])
    dom_link = f'{_ext_link(dom["url"], dom["registrar"])}（{_e(dom["cost_range"])}，{_e(dom["note"])}）'
    tc_lh = _ext_link("https://console.cloud.tencent.com/lighthouse/", "腾讯云轻量控制台")
    tc_lh_short = _ext_link("https://console.cloud.tencent.com/lighthouse/", "腾讯云控制台")
    tc_cam = _ext_link("https://console.cloud.tencent.com/cam/user/userList", "CAM 只读子账号管理")
    tc_cam_short = _ext_link("https://console.cloud.tencent.com/cam/user/userList", "新建只读 CAM 密钥")

    return {
        "<!-- {{LOCAL_NO_SERVER_GUIDE}} -->": (
            '<details id="no-server-guide" class="guide-disclosure"><summary>还没有服务器？查看 0~99 元/年选型与必开端口</summary>'
            f'<div class="guide-body"><ul class="guide-list">{vps_items}</ul>'
            f'<p><strong>系统与端口：</strong>{_e(req["os"])}；在云防火墙放行 {ports_text}。</p>'
            f'<p><strong>单机 vs 中转：</strong>{_e(topo["single_node"])}<br>{_e(topo["relay_pair"])}</p>'
            f'<p><strong>家宽与自定义域名：</strong>防 AI 封控可选 {_ext_link(isp["url"], isp["name"])}（{_e(isp["cost_range"])}）；{_e(dom["default_behavior"])} 如需自有域名可选 {dom_link}。</p>'
            f'<p class="field-note">核实日期：{checked} · {price_note}</p></div></details>'
        ),
        "{{AGENT_BRIEF}}": _e(data["agent_brief"]),
        "<!-- {{VAULT_WEBSHARE_GUIDE}} -->": (
            '<details id="vault-webshare-guide" class="guide-disclosure"><summary>如何获取 Webshare 静态住宅代理？</summary>'
            f'<div class="guide-body"><p>{_ext_link(isp["url"], "打开 Webshare 官网")}（{_e(isp["cost_range"])}）：{_e(isp["select_hint"])}</p>'
            f'<p><strong>可直接粘贴的格式：</strong>{isp_formats}</p>'
            f'<p class="field-note">核实日期：{checked} · {price_note}</p></div></details>'
        ),
        "<!-- {{PANEL_ONBOARDING_GUIDE}} -->": (
            '<details class="inner" id="panel-onboarding-guide" name="setup-ssh-help"><summary>还没有服务器或想看选型与可选域名？</summary>'
            f'<div class="guide-body small muted"><ul class="guide-list">{vps_items}</ul>'
            f'<p><b>系统与端口：</b>{_e(req["os"])}；放行 {ports_text}。</p>'
            f'<p><b>方案参考：</b>{_e(topo["single_node"])} {_e(topo["relay_pair"])}</p>'
            f'<p><b>自定义域名（可选）：</b>{_e(dom["default_behavior"])} 可选 {dom_link}。</p>'
            f'<p class="guide-footnote">核实日期：{checked} · {price_note}</p></div></details>'
        ),
        "<!-- {{PANEL_TC_CAM_GUIDE}} -->": f'<p class="small">{tc_lh} · {tc_cam} · <span class="muted">{_e(data["tencent_cam_note"])}</span></p>',
        "<!-- {{LOCAL_TC_CAM_GUIDE}} -->": f'<p class="field-note">{tc_lh_short} · {tc_cam_short}：{_e(data["tencent_cam_note"])}</p>',
    }


def apply_fragments(content: str, fragments: dict[str, str]) -> str:
    for placeholder, rendered in fragments.items():
        content = content.replace(placeholder, rendered)
    return content


def build(fragments: dict[str, str] | None = None) -> str:
    frags = fragments if fragments is not None else onboarding_fragments()
    gather = lambda sub, ext, sep: sep.join(read_file(p).rstrip() for p in sorted((SRC_DIR / sub).glob(f"*.{ext}")) if not p.name.startswith("local-"))
    out = read_file(SRC_DIR / "template.html")
    out = out.replace("/* {{STYLE}} */", gather("css", "css", "\n"))
    out = out.replace("<!-- {{BODY}} -->", apply_fragments(gather("html", "html", "\n"), frags))
    return out.replace("/* {{SCRIPT}} */", gather("js", "js", "\n\n"))


def _build_local(html_name: str, js_name: str, local_css: str, frags: dict[str, str]) -> str:
    page = apply_fragments(read_file(SRC_DIR / "html" / html_name), frags)
    scripts = "\n".join(read_file(SRC_DIR / "js" / n) for n in ("00-setup-input.js", js_name))
    return page.replace("/* {{STYLE}} */", local_css).replace("/* {{SCRIPT}} */", scripts)


def main():
    frags = onboarding_fragments()
    local_css = read_file(SRC_DIR / "css/local-setup.css")
    outputs = {
        TARGET: build(frags),
        ROOT / "web/local-setup.html": _build_local("local-setup.html", "local-setup.js", local_css, frags),
        ROOT / "web/local-vault.html": _build_local("local-vault.html", "local-vault.js", local_css, frags),
    }
    if "--check" in sys.argv:
        for target, synthesized in outputs.items():
            if not target.exists() or read_file(target) != synthesized:
                print(f"Error: {target} is out of sync with web/src/.")
                sys.exit(1)
        print("OK: web/index.html is up to date with web/src/.")
        sys.exit(0)
    for target, synthesized in outputs.items():
        target.write_text(synthesized, encoding="utf-8")
        print(f"Synthesized {target}")


if __name__ == "__main__":
    main()
