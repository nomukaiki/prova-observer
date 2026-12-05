import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

declare const process: { env: Record<string, string | undefined> };

// In development the api runs on :8080 and serves everything except the UI; the dev server
// proxies those paths so cookies and signed links work on one origin.
const api = process.env.PROVA_API_URL ?? "http://localhost:8080";
const proxied = ["/api", "/auth", "/blobs", "/uploads", "/oauth", "/.well-known", "/setup", "/mcp"];

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: Object.fromEntries(proxied.map((p) => [p, { target: api, changeOrigin: false }])),
  },
});
