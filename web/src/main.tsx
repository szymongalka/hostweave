// SPDX-License-Identifier: AGPL-3.0-or-later

import { applyTheme, loadTheme, ToastNotificationProvider } from "@canonical/react-components";
import { createRoot } from "react-dom/client";
import { HashRouter } from "react-router-dom";
import { App } from "./App";
import { Store } from "./store";
import "./styles.scss";

applyTheme(loadTheme());
matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => applyTheme(loadTheme())); // for the setting "system"
createRoot(document.getElementById("app")!).render(
  <HashRouter>
    <ToastNotificationProvider>
      <Store>
        <App />
      </Store>
    </ToastNotificationProvider>
  </HashRouter>,
);
