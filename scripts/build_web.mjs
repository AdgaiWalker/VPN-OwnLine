#!/usr/bin/env node
// Synthesizes web/index.html, web/local-setup.html, web/local-vault.html,
// web/change-password.html, and web/backup-crypto.js from TypeScript sources in web/src/.
// Uses Node.js built-in stripTypeScriptTypes (zero external npm dependencies).
import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { fileURLToPath } from "node:url";
import { stripTypeScriptTypes } from "node:module";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.dirname(__dirname);
const SRC_DIR = path.join(ROOT, "web", "src");
const ONBOARDING_PATH = path.join(SRC_DIR, "data", "onboarding.json");
const PASSWORD_POLICY_PATH = path.join(ROOT, "contracts", "password-policy.json");

function minifyCss(css) {
  return css
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .replace(/[ \t]*\n[ \t]*/g, "\n")
    .replace(/\n{2,}/g, "\n")
    .trim();
}

function passwordPolicyJson() {
  const raw = JSON.parse(readUtf8(PASSWORD_POLICY_PATH));
  return JSON.stringify({
    min_length: raw.min_length || 12,
    min_variety_under_16: raw.min_variety_under_16 || 2,
    weak_prefixes: Array.isArray(raw.weak_prefixes) ? raw.weak_prefixes : [],
    blocklist: Array.isArray(raw.blocklist) ? raw.blocklist : [],
  });
}

function readUtf8(p) {
  return fs.readFileSync(p, "utf8").replaceAll("\r\n", "\n");
}

function escapeHtml(v) {
  return String(v || "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#x27;");
}

function extLink(url, label) {
  const raw = String(url || "").trim();
  if (!raw.startsWith("https://")) {
    throw new Error(`onboarding resource url must use https://: ${raw}`);
  }
  return `<a href="${escapeHtml(raw)}" target="_blank" rel="noopener noreferrer">${escapeHtml(label)}</a>`;
}

export function loadTsExport(filePath, exportName) {
  const raw = readUtf8(filePath);
  const stripped = stripTypeScriptTypes(raw, { mode: "strip" });
  const rewritten = stripped.replace(
    new RegExp(`^\\s*export\\s+const\\s+${exportName}\\b`, "m"),
    `globalThis.__ownlineOut`,
  );
  const ctx = vm.createContext({ __ownlineOut: undefined });
  vm.runInContext(rewritten, ctx, { filename: filePath });
  if (typeof ctx.__ownlineOut !== "string") {
    throw new Error(`Expected string export ${exportName} in ${filePath}`);
  }
  return ctx.__ownlineOut;
}

export function stripScriptTs(filePath) {
  const raw = readUtf8(filePath);
  return stripTypeScriptTypes(raw, { mode: "strip" }).replaceAll("/* {{PASSWORD_POLICY}} */null", passwordPolicyJson());
}

function onboardingFragments() {
  const d = JSON.parse(readUtf8(ONBOARDING_PATH));
  const chk = escapeHtml(d.checked_at);
  const pnote = escapeHtml(d.price_note);
  const vps = d.vps_options
    .map((i) => `<li>${extLink(i.url, i.name)}：${escapeHtml(i.cost_range)}；${escapeHtml(i.note)}</li>`)
    .join("");
  const { server_requirements: req, topology_advice: topo, webshare_isp: isp, custom_domain: dom } = d;
  const ports = escapeHtml(req.ports.join("、"));
  const fmts = isp.paste_formats.map((f) => `<code>${escapeHtml(f)}</code>`).join(" ");
  const dlink = `${extLink(dom.url, dom.registrar)}（${escapeHtml(dom.cost_range)}，${escapeHtml(dom.note)}）`;
  const purity = isp.purity_check_url ? ` · ${extLink(isp.purity_check_url, "IPPure 纯净度检测")}` : "";
  const lhU = "https://console.cloud.tencent.com/lighthouse/";
  const camU = "https://console.cloud.tencent.com/cam/user/userList";
  return {
    "<!-- {{LOCAL_NO_SERVER_GUIDE}} -->": `<details id="no-server-guide" class="guide-disclosure"><summary>还没有服务器？查看 0~99 元/年选型与必开端口</summary><div class="guide-body"><ul class="guide-list">${vps}</ul><p><strong>系统与端口：</strong>${escapeHtml(req.os)}；在云防火墙放行 ${ports}。</p><p><strong>单机 vs 中转：</strong>${escapeHtml(topo.single_node)}<br>${escapeHtml(topo.relay_pair)}</p><p><strong>家宽与自定义域名：</strong>防 AI 封控可选 ${extLink(isp.url, isp.name)}（${escapeHtml(isp.cost_range)}）；${escapeHtml(dom.default_behavior)} 如需自有域名可选 ${dlink}。</p><p class="field-note">核实日期：${chk} · ${pnote}</p></div></details>`,
    "{{AGENT_BRIEF}}": escapeHtml(d.agent_brief),
    "<!-- {{VAULT_WEBSHARE_GUIDE}} -->": `<details id="vault-webshare-guide" class="guide-disclosure"><summary>如何获取 Webshare 静态住宅代理？</summary><div class="guide-body"><p>${extLink(isp.url, "打开 Webshare 官网")}（${escapeHtml(isp.cost_range)}）${purity}：${escapeHtml(isp.select_hint)}</p><p><strong>可直接粘贴的格式：</strong>${fmts}</p><p class="field-note">核实日期：${chk} · ${pnote}</p></div></details>`,
    "<!-- {{PANEL_ONBOARDING_GUIDE}} -->": `<details class="inner" id="panel-onboarding-guide" name="setup-ssh-help"><summary>还没有服务器或想看选型与可选域名？</summary><div class="guide-body small muted"><ul class="guide-list">${vps}</ul><p><b>系统与端口：</b>${escapeHtml(req.os)}；放行 ${ports}。</p><p><b>方案参考：</b>${escapeHtml(topo.single_node)} ${escapeHtml(topo.relay_pair)}</p><p><b>自定义域名（可选）：</b>${escapeHtml(dom.default_behavior)} 可选 ${dlink}。</p><p class="guide-footnote">核实日期：${chk} · ${pnote}</p></div></details>`,
    "<!-- {{PANEL_TC_CAM_GUIDE}} -->": `<p class="small">${extLink(lhU, "腾讯云轻量控制台")} · ${extLink(camU, "CAM 只读子账号管理")} · <span class="muted">${escapeHtml(d.tencent_cam_note)}</span></p>`,
    "<!-- {{LOCAL_TC_CAM_GUIDE}} -->": `<p class="field-note">${extLink(lhU, "腾讯云控制台")} · ${extLink(camU, "新建只读 CAM 密钥")}：${escapeHtml(d.tencent_cam_note)}</p>`,
  };
}

function applyFragments(content, fragments) {
  let out = content;
  for (const [k, v] of Object.entries(fragments)) {
    if (out.includes(k)) {
      out = out.replaceAll(k, v);
    }
  }
  return out;
}

function gatherStyles() {
  const dir = path.join(SRC_DIR, "styles");
  return minifyCss(
    fs
      .readdirSync(dir)
      .filter((f) => f.endsWith(".ts") && !f.startsWith("local-"))
      .sort()
      .map((f) => loadTsExport(path.join(dir, f), "css").trimEnd())
      .join("\n"),
  );
}

function gatherViews() {
  const dir = path.join(SRC_DIR, "views");
  return fs
    .readdirSync(dir)
    .filter((f) => f.endsWith(".ts") && !f.startsWith("local-") && f !== "template.ts" && f !== "change-password.ts")
    .sort()
    .map((f) => loadTsExport(path.join(dir, f), "html").trimEnd())
    .join("\n");
}

function gatherScripts() {
  const dir = path.join(SRC_DIR, "ts");
  const files = fs
    .readdirSync(dir)
    .filter((f) => f.endsWith(".ts") && !f.endsWith(".d.ts") && !f.startsWith("local-") && f !== "backup-crypto.ts")
    .sort();
  return [stripScriptTs(path.join(dir, "backup-crypto.ts")).trimEnd(), ...files.map((f) => stripScriptTs(path.join(dir, f)).trimEnd())].join("\n\n");
}

function buildIndex(frags) {
  const tpl = loadTsExport(path.join(SRC_DIR, "views", "template.ts"), "html");
  return tpl
    .replace("/* {{STYLE}} */", () => gatherStyles())
    .replace("<!-- {{BODY}} -->", () => applyFragments(gatherViews(), frags))
    .replace("/* {{SCRIPT}} */", () => gatherScripts());
}

function buildLocal(viewName, tsName, localCss, frags) {
  const page = applyFragments(loadTsExport(path.join(SRC_DIR, "views", viewName), "html"), frags);
  const scripts = `${stripScriptTs(path.join(SRC_DIR, "ts", "00-setup-input.ts"))}\n${stripScriptTs(path.join(SRC_DIR, "ts", tsName))}`;
  return page
    .replace("/* {{STYLE}} */", () => localCss)
    .replace("/* {{SCRIPT}} */", () => scripts);
}

function main() {
  const frags = onboardingFragments();
  const localCss = minifyCss(loadTsExport(path.join(SRC_DIR, "styles", "local-setup.ts"), "css"));
  const tokensCss = minifyCss(loadTsExport(path.join(SRC_DIR, "styles", "01-variables.ts"), "css"));
  const cpRaw = loadTsExport(path.join(SRC_DIR, "views", "change-password.ts"), "html");
  const cpHtml = cpRaw
    .replace("/* {{TOKENS}} */", () => tokensCss)
    .replace("/* {{PASSWORD_POLICY}} */null", () => passwordPolicyJson());
  const outputs = {
    [path.join(ROOT, "web", "index.html")]: buildIndex(frags),
    [path.join(ROOT, "web", "local-setup.html")]: buildLocal("local-setup.ts", "local-setup.ts", localCss, frags),
    [path.join(ROOT, "web", "local-vault.html")]: buildLocal("local-vault.ts", "local-vault.ts", localCss, frags),
    [path.join(ROOT, "web", "change-password.html")]: cpHtml,
    [path.join(ROOT, "web", "backup-crypto.js")]: stripScriptTs(path.join(SRC_DIR, "ts", "backup-crypto.ts")),
  };
  if (process.argv.includes("--check")) {
    for (const [target, synth] of Object.entries(outputs)) {
      if (!fs.existsSync(target) || readUtf8(target) !== synth) {
        console.error(`Error: ${target} is out of sync with web/src/.`);
        process.exit(1);
      }
    }
    console.log("OK: web/index.html and generated web assets are up to date with web/src/ TypeScript sources.");
    process.exit(0);
  }
  for (const [target, synth] of Object.entries(outputs)) {
    fs.writeFileSync(target, synth, "utf8");
    console.log(`Synthesized ${target}`);
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main();
}
