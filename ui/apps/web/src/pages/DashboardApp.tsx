import type { ComponentType } from "preact";
import { useEffect, useState } from "preact/hooks";
import { useImeGuardEffect } from "@ownline/ui-kit";
import { Topbar } from "../dashboard/Topbar";
import { HeroConnect } from "../dashboard/HeroConnect";
import { QuotaBanner } from "../dashboard/QuotaBanner";
import { NodesSection } from "../dashboard/NodesSection";
import { MaintenanceBand } from "../dashboard/MaintenanceBand";
import { activeModal, hydrateFromSwr, refreshBootstrap, scene, settings, startLiveSync, toastMsg } from "../dashboard/state";

function useLazyComponent(active: boolean, loader: () => Promise<ComponentType>) {
  const [Comp, setComp] = useState<ComponentType | null>(null);
  useEffect(() => {
    if (!active || Comp) return;
    let alive = true;
    void loader().then((c) => {
      if (alive) setComp(() => c);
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
    return startLiveSync();
  }, []);

  const SetupView = useLazyComponent(scene.value === "setup", loadSetup);
  const Modals = useLazyComponent(activeModal.value !== null, loadModals);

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
        <span>Evergreen</span>
        <span>OwnLine</span>
        <span class="mono" id="footer-version-tag">
          {settings.value.version || "v1.0.3"}
        </span>
      </footer>
      {Modals && <Modals />}
    </div>
  );
}
