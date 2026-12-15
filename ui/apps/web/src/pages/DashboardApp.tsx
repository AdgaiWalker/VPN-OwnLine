import { useEffect } from "preact/hooks";
import { createImeGuard } from "@ownline/core-sdk";
import { Topbar } from "../dashboard/Topbar";
import { HeroConnect } from "../dashboard/HeroConnect";
import { QuotaBanner } from "../dashboard/QuotaBanner";
import { NodesSection } from "../dashboard/NodesSection";
import { MaintenanceBand } from "../dashboard/MaintenanceBand";
import { SetupView } from "../dashboard/SetupView";
import { Modals } from "../dashboard/Modals";
import {
  hydrateFromSwr,
  refreshBootstrap,
  scene,
  settings,
  startLiveSync,
  toastMsg,
} from "../dashboard/state";

export function DashboardApp() {
  useEffect(() => {
    hydrateFromSwr();
    void refreshBootstrap();
    const stopSync = startLiveSync();
    const guard = createImeGuard();
    const onCompEnd = (ev: Event) => guard.markCompositionEnd(ev.target);
    const onKeyDown = (ev: KeyboardEvent) => {
      if (guard.shouldBlockKeydown(ev)) ev.preventDefault();
    };
    document.addEventListener("compositionend", onCompEnd, true);
    document.addEventListener("keydown", onKeyDown, true);
    return () => {
      stopSync();
      document.removeEventListener("compositionend", onCompEnd, true);
      document.removeEventListener("keydown", onKeyDown, true);
    };
  }, []);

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
          <SetupView />
        )}
      </main>
      <footer class="site-footer">
        <span>Evergreen</span>
        <span>OwnLine</span>
        <span class="mono" id="footer-version-tag">
          {settings.value.version || "v1.0.3"}
        </span>
      </footer>
      <Modals />
    </div>
  );
}
