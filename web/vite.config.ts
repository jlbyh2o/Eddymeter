/// <reference types="vitest/config" />
import { fileURLToPath, URL } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// The Vite dev server listens on PORT (default 5173) and forwards API calls to
// the Go service's HTTPS listener at FLOWALYZER_API_URL (default
// https://127.0.0.1:8443).
const devPort = Number(process.env.PORT ?? 5173);
const apiURL = process.env.FLOWALYZER_API_URL ?? "https://127.0.0.1:8443";

export default defineConfig({
  plugins: [tanstackRouter({ target: "react", autoCodeSplitting: true }), react(), tailwindcss()],
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
  server: {
    port: devPort,
    strictPort: true,
    proxy: {
      "/api": {
        target: apiURL,
        // The Go service uses a self-signed certificate in development.
        secure: false,
        // Keep the browser's Host header so the service's cross-origin
        // checks see the request as coming from the dev server's own origin.
        changeOrigin: false,
      },
    },
  },
  build: {
    // The Go binary embeds the UI from this directory (see internal/webui).
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
  },
});
