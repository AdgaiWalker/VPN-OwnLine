import { render } from "preact";
import "@ownline/ui-kit/src/tokens.css";
import { App } from "./App";

const rootEl = document.getElementById("root");
if (rootEl) {
  render(<App />, rootEl);
}
