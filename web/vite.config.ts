/// <reference types="vitest/config" />
import { fileURLToPath, URL } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// The Vite dev server listens on PORT (default 5173) and forwards API calls to
// the Go service at FLOWALYZER_API_URL (default http://127.0.0.1:8080).
const devPort = Number(process.env.PORT ?? 5173);
const apiURL = process.env.FLOWALYZER_API_URL ?? "http://127.0.0.1:8080";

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
      "/api": apiURL,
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
