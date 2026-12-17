// SPDX-License-Identifier: AGPL-3.0-or-later

import { readFileSync } from "node:fs";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { sampleAgent } from "./dev";

export default defineConfig({
  base: "./",
  plugins: [react(), sampleAgent()],
  // Wersja ESM pozwala pominąć nieużywane komponenty.
  resolve: { alias: [{ find: /^@canonical\/react-components$/, replacement: "@canonical/react-components/dist/esm" }] },
  css: {
    preprocessorOptions: {
      scss: {
        // react-components musi widzieć te same ustawienia co reszta stylów
        additionalData: readFileSync("src/_settings.scss", "utf-8"),
        silenceDeprecations: ["global-builtin", "import", "if-function"],
      },
    },
  },
  server: { fs: { allow: [".."] }, host: "127.0.0.1", port: 5199, strictPort: true },
});
