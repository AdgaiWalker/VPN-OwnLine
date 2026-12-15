import { hydrate } from "preact";
import "../styles/tokens-base.css";
import "../styles/local-surface.css";
import { LocalVaultApp } from "../pages/LocalVaultApp";

const root = document.getElementById("root");
if (root) {
  hydrate(<LocalVaultApp />, root);
}
