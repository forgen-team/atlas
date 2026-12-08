import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// The build lands in internal/webui/dist and is embedded into the Go binary.
// `npm run dev` proxies /v1 to a running `atlas -no-browser` on :4720
// (override with ATLAS_DEV_API, e.g. http://127.0.0.1:4722).
//
// `npm run build` = the public (OSS) build: the Witems link and punisher export screens are compiled out
// (__WITEMS__ / __PUNISHER__ false — the Go build without `-tags witems,punisher` has no such routes).
// `npm run build:internal` (`--mode internal`) = the in-house standalone build with both on
// (`npx vite --mode internal` for the same in dev).
const root = fileURLToPath(new URL(".", import.meta.url));

export default defineConfig(({ mode }) => {
  const internal = JSON.stringify(mode === "internal");
  return {
    define: { __WITEMS__: internal, __PUNISHER__: internal },
    plugins: [react()],
    resolve: {
      alias: { "@": root },
    },
    build: {
      outDir: fileURLToPath(new URL("../internal/webui/dist", import.meta.url)),
      // Keep dist/.gitkeep (go:embed needs the directory); the Makefile clears old files.
      emptyOutDir: false,
      chunkSizeWarningLimit: 2000,
    },
    server: {
      port: 5173,
      proxy: { "/v1": process.env.ATLAS_DEV_API ?? "http://127.0.0.1:4720" },
    },
  };
});
