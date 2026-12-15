import { hydrate } from "preact";
import "../styles/tokens-base.css";
import "../styles/local-surface.css";
import { LocalSetupApp } from "../pages/LocalSetupApp";

const root = document.getElementById("root");
if (root) {
  hydrate(<LocalSetupApp />, root);
}
