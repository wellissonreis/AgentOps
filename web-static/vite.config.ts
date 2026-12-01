import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

export default defineConfig({
  base: "./", // works under any path of a static host
  plugins: [react()],
  build: { modulePreload: { polyfill: false } },
  worker: { format: "iife" },
  test: { environment: "jsdom" },
});
