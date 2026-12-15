import { hydrate } from "preact";
import "../styles/tokens-base.css";
import "../styles/change-password.css";
import { ChangePasswordApp } from "../pages/ChangePasswordApp";

const root = document.getElementById("root");
if (root) {
  hydrate(<ChangePasswordApp />, root);
}
