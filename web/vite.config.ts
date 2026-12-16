import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "vite";

// The console is a static site in dist/, deployed apart from weir.
// `pnpm dev` proxies the admin API to the weir at WEIR_SERVER, so the
// console calls its own origin as it does behind a reverse proxy.
const server = process.env.WEIR_SERVER ?? "http://127.0.0.1:8080";

export default defineConfig({
  base: "./",
  plugins: [react(), tailwindcss()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    assetsDir: "assets",
    // The console is one main chunk, about 260 kB gzipped with Base UI and
    // Motion; it is loaded once and cached, so splitting it buys little.
    chunkSizeWarningLimit: 900,
  },
  server: {
    proxy: {
      "/weir/v1": server,
    },
  },
});
