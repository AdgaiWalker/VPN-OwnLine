import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { BrandMark, Icon } from "../kit";
import { translate } from "../sdk";
import { activeModal, hasUpdate, healthSummary, opsOpen, scene, user } from "./state";

function isWeChatBrowser(): boolean {
  if (typeof navigator === "undefined") return false;
  return /MicroMessenger|WeChat/i.test(navigator.userAgent || "");
}

function hasNativePopover(): boolean {
  if (typeof HTMLElement === "undefined") return false;
  const proto = HTMLElement.prototype as unknown as Record<string, unknown>;
  return typeof proto.showPopover === "function" && typeof proto.hidePopover === "function";
}

function hasAnchorPositioning(): boolean {
  return typeof CSS !== "undefined" && typeof CSS.supports === "function" && CSS.supports("position-area: block-end");
}

export function Topbar() {
  const hs = healthSummary.value;
  const u = typeof user.value === "string" && user.value ? user.value : "admin";
  const initial = u.slice(0, 1).toUpperCase();
  const brand = translate("app_title", "zh");
  const [supportsPopover, setSupportsPopover] = useState(false);

  const wrapRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const [fallbackAnchored, setFallbackAnchored] = useState(false);

  useEffect(() => {
    if (hasNativePopover()) setSupportsPopover(true);
  }, []);

  useLayoutEffect(() => {
    const menu = menuRef.current;
    if (!supportsPopover || !menu) return;
    menu.removeAttribute("hidden");
    if (!menu.hasAttribute("popover")) menu.setAttribute("popover", "auto");
    const onBeforeToggle = (e: Event) => {
      const nextOpen = (e as Event & { newState?: string }).newState === "open";
      if (nextOpen && !hasAnchorPositioning() && triggerRef.current) {
        const rect = triggerRef.current.getBoundingClientRect();
        const top = Math.min(window.innerHeight - 260, Math.max(8, rect.bottom + 6));
        const right = Math.max(8, window.innerWidth - rect.right);
        menu.style.top = `${Math.round(top)}px`;
        menu.style.right = `${Math.round(right)}px`;
        menu.style.left = "auto";
        setFallbackAnchored(true);
      }
    };
    const onToggle = (e: Event) => {
      const nextOpen = (e as Event & { newState?: string }).newState === "open";
      setMenuOpen(nextOpen);
      if (!nextOpen) {
        menu.style.top = "";
        menu.style.right = "";
        menu.style.left = "";
        setFallbackAnchored(false);
      }
    };
    menu.addEventListener("beforetoggle", onBeforeToggle);
    menu.addEventListener("toggle", onToggle);
    return () => {
      menu.removeEventListener("beforetoggle", onBeforeToggle);
      menu.removeEventListener("toggle", onToggle);
    };
  }, [supportsPopover]);

  useEffect(() => {
    if (supportsPopover || !menuOpen) return;
    const onPointerDown = (e: PointerEvent | MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setMenuOpen(false);
        triggerRef.current?.focus();
      }
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [supportsPopover, menuOpen]);

  const closeMenu = () => {
    const menu = menuRef.current as (HTMLDivElement & { hidePopover?: () => void }) | null;
    if (supportsPopover && menu) {
      try {
        if (menu.matches(":popover-open")) {
          menu.hidePopover?.();
          return;
        }
      } catch {
        // fallback below
      }
    }
    setMenuOpen(false);
  };

  return (
    <>
      <header class="topbar">
        <a
          class="brand"
          href="#"
          aria-label={brand}
          onClick={(e) => {
            e.preventDefault();
            scene.value = "dashboard";
            opsOpen.value = false;
          }}
        >
          <BrandMark />
          <span class="brand-title">{brand}</span>
        </a>
        <div class="topbar-actions">
          <button
            class="pill-preview"
            id="status-pill"
            type="button"
            title="查看运行状态"
            onClick={() => {
              scene.value = "dashboard";
              opsOpen.value = true;
            }}
          >
            <span id="status-dot" class={`status-dot ${hs.level === "muted" ? "" : hs.level}`} />
            <span id="status-text">{hs.text}</span>
          </button>
          <div class="topbar-more-wrap" ref={wrapRef}>
            <button
              ref={triggerRef}
              class="topbar-more-btn"
              id="btn-topbar-more"
              type="button"
              aria-label="更多选项"
              aria-controls="topbar-more-menu"
              aria-expanded={menuOpen}
              title="设置、反馈与仓库"
              {...(supportsPopover
                ? ({ popovertarget: "topbar-more-menu" } as Record<string, unknown>)
                : { onClick: () => setMenuOpen((v) => !v) })}
            >
              <Icon name="more-horizontal" size={16} />
              {hasUpdate.value && <span id="settings-update-dot" class="update-dot" />}
            </button>
            <div
              ref={menuRef}
              id="topbar-more-menu"
              class={`topbar-more-menu${menuOpen ? " is-open" : ""}${fallbackAnchored ? " is-anchored-fallback" : ""}`}
              data-ux-single-stroke="true"
              hidden={!supportsPopover && !menuOpen}
              {...(supportsPopover ? ({ popover: "auto" } as Record<string, unknown>) : {})}
            >
              <button
                class="topbar-menu-item"
                id="btn-footer-settings"
                type="button"
                aria-label="偏好设置"
                onClick={() => {
                  closeMenu();
                  activeModal.value = { kind: "settings" };
                }}
              >
                <Icon name="settings" size={15} />
                <span>偏好设置与更新</span>
                {hasUpdate.value && <span class="topbar-menu-dot" aria-hidden="true" />}
              </button>
              <button
                class="topbar-menu-item"
                id="btn-footer-feedback"
                type="button"
                aria-label="快捷反馈"
                onClick={() => {
                  closeMenu();
                  activeModal.value = { kind: "feedback" };
                }}
              >
                <Icon name="message-square" size={15} />
                <span>反馈与诊断</span>
              </button>
              <hr class="topbar-menu-sep" aria-hidden="true" />
              <a
                class="topbar-menu-item"
                id="btn-topbar-github"
                href="https://github.com/AdgaiWalker/VPN-OwnLine"
                target="_blank"
                rel="noopener noreferrer"
                aria-label="GitHub 仓库"
                onClick={closeMenu}
              >
                <Icon name="external-link" size={15} />
                <span>GitHub 开源仓库</span>
              </a>
              <a
                class="topbar-menu-item"
                id="btn-topbar-author"
                href="https://www.iwalk.pro/"
                target="_blank"
                rel="noopener noreferrer"
                aria-label="Walker · Dora (iwalk.pro)"
                onClick={closeMenu}
              >
                <Icon name="globe" size={15} />
                <span>Walker · iwalk.pro</span>
              </a>
              <a
                class="topbar-menu-item"
                id="btn-topbar-goodloop"
                href="https://goodloop.si/"
                target="_blank"
                rel="noopener noreferrer"
                aria-label="Goodloop (goodloop.si)"
                onClick={closeMenu}
              >
                <Icon name="globe" size={15} />
                <span>Goodloop · goodloop.si</span>
              </a>
            </div>
          </div>
          <button
            class="user-pill-btn"
            id="btn-open-account"
            type="button"
            aria-label="账户与安全"
            title="账户与安全"
            onClick={() => {
              activeModal.value = { kind: "account" };
            }}
          >
            <span class="user-avatar" id="topbar-user-avatar">
              {initial}
            </span>
            <span id="topbar-user-name">{u}</span>
          </button>
        </div>
      </header>
      {isWeChatBrowser() && (
        <div id="wx-tip" class="wx-tip" role="note">
          <Icon name="alert" size={16} className="text-warn" />
          <span>检测到微信或应用内浏览器，请点击右上角“在浏览器中打开”以便正常导入订阅。</span>
        </div>
      )}
    </>
  );
}
