import "../styles/tokens-base.css";
import "../styles/dashboard.css";
import { hydrate } from "preact";
import { DashboardApp } from "../pages/DashboardApp";

const root = document.getElementById("root");
if (root) {
  hydrate(<DashboardApp />, root);
}
