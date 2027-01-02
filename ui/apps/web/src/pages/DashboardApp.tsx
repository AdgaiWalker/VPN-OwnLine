import type { ComponentType } from "preact";
import { useEffect, useState } from "preact/hooks";
import { useImeGuardEffect } from "../kit";
import { APP_VERSION } from "../sdk";
import { Topbar } from "../dashboard/Topbar";
import { HeroConnect } from "../dashboard/HeroConnect";
import { QuotaBanner } from "../dashboard/QuotaBanner";
import { NodesSection } from "../dashboard/NodesSection";
import { MaintenanceBand } from "../dashboard/MaintenanceBand";
import { activeModal, hydrateFromSwr, notify, refreshBootstrap, scene, settings, startLiveSync, toastMsg } from "../dashboard/state";

function useLazyComponent(active: boolean, loader: () => Promise<ComponentType>, onError: () => void) {
  const [Comp, setComp] = useState<ComponentType | null>(null);
  useEffect(() => {
    if (!active || Comp) return;
    let alive = true;
    void loader()
      .then((c) => {
        if (alive) setComp(() => c);
      })
      .catch(() => {
        if (alive) onError();
      });
    return () => { alive = false; };
  }, [active, Comp]);
  return Comp;
}

const loadSetup = () => import("../dashboard/SetupView").then((m) => m.SetupView);
const loadModals = () => import("../dashboard/Modals").then((m) => m.Modals);

export function DashboardApp() {
  useImeGuardEffect();
  useEffect(() => {
    hydrateFromSwr();
    void refreshBootstrap();
    const openDevice = () => {
      const match = /^#device=([a-f0-9]{32})$/.exec(window.location.hash);
      if (!match) return;
      activeModal.value = {kind: "qr", deviceId: match[1]};
      history.replaceState(null, "", window.location.pathname + window.location.search);
    };
    openDevice();
    window.addEventListener("hashchange", openDevice);
    const stop = startLiveSync();
    return () => { window.removeEventListener("hashchange", openDevice); stop(); };
  }, []);

  const SetupView = useLazyComponent(scene.value === "setup", loadSetup, () => {
    notify("页面资源已更新或加载失败，请刷新页面后重试");
    scene.value = "dashboard";
  });
  const Modals = useLazyComponent(activeModal.value !== null, loadModals, () => {
    notify("页面资源已更新或加载失败，请刷新页面后重试");
    activeModal.value = null;
  });

  return (
    <div class="page">
      <Topbar />
      {toastMsg.value && (
        <div class="banner" role="status" id="dashboard-toast">
          <span class="small">{toastMsg.value}</span>
        </div>
      )}
      <main class="panel-card" id="card-serving">
        {scene.value === "dashboard" ? (
          <div id="view-dashboard" class="panel-card">
            <HeroConnect />
            <QuotaBanner />
            <NodesSection />
            <MaintenanceBand />
          </div>
        ) : (
          SetupView && <SetupView />
        )}
      </main>
      <footer class="site-footer">
        <span>长青 · Evergreen</span>
        <nav class="footer-links" aria-label="相关站点">
          <a
            class="footer-link"
            id="footer-author-link"
            href="https://www.iwalk.pro/"
            target="_blank"
            rel="noopener noreferrer"
            title="访问 iwalk.pro"
          >
            Walker · Dora
          </a>
          <span class="footer-sep" aria-hidden="true">/</span>
          <a
            class="footer-link"
            id="footer-goodloop-link"
            href="https://goodloop.si/"
            target="_blank"
            rel="noopener noreferrer"
            title="访问 Goodloop"
          >
            Goodloop
          </a>
        </nav>
        <span class="mono" id="footer-version-tag">
          {settings.value.version || APP_VERSION}
        </span>
      </footer>
      {Modals && <Modals />}
    </div>
  );
}
