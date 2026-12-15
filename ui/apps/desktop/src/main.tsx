import { render } from "preact";
import "../../web/src/styles/tokens-base.css";
import "../../web/src/styles/dashboard.css";
import { App } from "./App";

const rootEl = document.getElementById("root");
if (rootEl) {
  render(<App />, rootEl);
}
