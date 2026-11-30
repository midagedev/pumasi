import { defineConfig, type Plugin } from "vite";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import { writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import { stamp } from "./scripts/stamp.ts";

const root = dirname(fileURLToPath(import.meta.url));
// The bundle goes where go:embed serves it: the binary serves it at /next/.
const outDir = join(root, "..", "internal", "controller", "web", "next");

// source.txt: the hash of the sources this bundle was built from.
const stampPlugin = (): Plugin => ({
  name: "pumasi-stamp",
  apply: "build",
  closeBundle() {
    writeFileSync(join(outDir, "source.txt"), stamp(root) + "\n");
  },
});

export default defineConfig({
  base: "./", // relative: a sub-path mount and /next/ both work
  plugins: [svelte(), stampPlugin()],
  build: {
    outDir,
    emptyOutDir: true,
    sourcemap: false,
    assetsDir: "assets",
    reportCompressedSize: false,
  },
  server: {
    // npm run dev: the API of a controller or a demo (pumasi open --demo -listen 127.0.0.1:7420)
    proxy: { "/api": process.env.PUMASI_API || "http://127.0.0.1:7420" },
  },
});
