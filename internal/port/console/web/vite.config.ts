import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig, type Plugin } from "vite";

// The build lands beside this directory, in the Go package that embeds it, so `go build` needs
// no Node.js. `pnpm dev` proxies the API to the weir at WEIR_SERVER and
// answers the console's configuration itself, with WEIR_MODE=personal
// for a personal gateway.
const server = process.env.WEIR_SERVER ?? "http://127.0.0.1:8080";

function devConfig(): Plugin {
  return {
    name: "weir-dev-config",
    configureServer(s) {
      s.middlewares.use("/console/config.json", (_req, res) => {
        res.setHeader("Content-Type", "application/json");
        res.end(JSON.stringify({ mode: process.env.WEIR_MODE ?? "team", version: "dev" }));
      });
    },
  };
}

export default defineConfig({
  base: "./",
  plugins: [react(), tailwindcss(), devConfig()],
  build: {
    outDir: "../dist",
    emptyOutDir: true,
    assetsDir: "assets",
  },
  server: {
    proxy: {
      "/weir/v1": server,
      "/personal": server,
    },
  },
});
