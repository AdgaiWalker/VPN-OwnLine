import React from "react";
import { createRoot } from "react-dom/client";
import "@ownline/ui-kit/src/tokens.css";
import { App } from "./App";

const rootEl = document.getElementById("root");
if (rootEl) {
  createRoot(rootEl).render(
    <React.StrictMode>
      <App />
    </React.StrictMode>,
  );
}
