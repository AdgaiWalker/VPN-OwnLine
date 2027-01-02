import { useState } from "preact/hooks";
import { Icon } from "../../kit";
import { utf8ToBase64 } from "../../sdk";
import { copyText, dashboardApi } from "../api";
import { activeModal, notify, refreshBootstrap, subUrl } from "../state";
import { isIosClient, maskSubUrl } from "./modalHelpers";

export function ClientHubBody({ onClose }: { onClose: () => void }) {
  const [revealUrl, setRevealUrl] = useState(false);
  const url = subUrl.value;
  const urlClass = `copy-box${revealUrl ? "" : " is-masked"}`;
  const clashEnc = url ? encodeURIComponent(`${url}?format=clash`) : "";
  const sr = { href: `shadowrocket://add/sub://${utf8ToBase64(url)}?remark=Evergreen`, icon: "/assets/icons/shadowrocket.svg", label: "导入 Shadowrocket" };
  const fl = { href: `flclash://install-config?url=${clashEnc}`, icon: "/assets/icons/flclash.svg", label: "导入 FL Clash" };
  const cl = { href: `clash://install-config?url=${clashEnc}`, icon: "/assets/icons/clash.svg", label: "导入 Clash / Mihomo" };
  const links = url ? (isIosClient() ? [sr, fl, cl] : [fl, cl, sr]).map((l, i) => ({ ...l, primary: i === 0 })) : [];

  const rotateSub = () => {
    activeModal.value = {
      kind: "confirm",
      title: "重置订阅链接令牌",
      message: "重置后旧订阅链接将立即失效，所有设备需要重新导入新链接。确认重置？",
      confirmLabel: "确认重置",
      danger: true,
      onConfirm: async () => {
        await dashboardApi.postRotate();
        notify("订阅令牌已轮换");
        await refreshBootstrap();
      },
    };
  };

  return (
    <>
      <div class="sub-mask-row">
        <div class={urlClass} style="flex:1">{revealUrl ? url || "订阅链接未就绪" : maskSubUrl(url)}</div>
        {url && (
          <button
            class="btn tiny"
            type="button"
            aria-pressed={revealUrl}
            onClick={() => setRevealUrl((v) => !v)}
          >
            <Icon name={revealUrl ? "eye-off" : "eye"} size={13} />
            <span>{revealUrl ? "隐藏" : "显示"}</span>
          </button>
        )}
      </div>
      <div class="client-links">
        {links.map((l) => (
          <a key={l.label} class={`btn${l.primary ? " primary" : ""}`} href={l.href}>
            <img class="client-icon" src={l.icon} width={16} height={16} alt="" aria-hidden="true" />
            <span>{l.label}</span>
          </a>
        ))}
        <button class="btn" type="button" onClick={() => void copyText(url).then((ok) => notify(ok ? "订阅链接已复制" : "请手动复制"))}>
          <Icon name="copy" size={14} /><span>复制通用订阅</span>
        </button>
      </div>
      <details class="card-subtle">
        <summary class="small" style="cursor:pointer;font-weight:600">防 DNS / WebRTC 泄漏建议</summary>
        <p class="small muted" style="margin:6px 0 0">客户端请开启 TUN / 远程 DNS 解析（Fake-IP 或 DoH），避免本地明文 DNS 泄漏。</p>
      </details>
      <details class="card-subtle">
        <summary class="small muted" style="cursor:pointer;font-weight:500">高级：订阅链接泄露或重置</summary>
        <p class="small muted" style="margin:6px 0 10px">重置令牌后，旧订阅链接将立即失效，所有已连接设备需要重新导入。</p>
        <button class="btn tiny danger" type="button" onClick={rotateSub}>重置订阅令牌</button>
      </details>
      <div class="dialog-actions">
        <button class="btn tiny primary" type="button" onClick={onClose}>完成</button>
      </div>
    </>
  );
}
