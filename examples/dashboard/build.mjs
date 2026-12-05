import { build } from "esbuild";
import { execFileSync } from "node:child_process";
import { mkdir, readFile, writeFile } from "node:fs/promises";

await mkdir("dist", { recursive: true });
execFileSync("node_modules/.bin/tailwindcss", ["-i", "styles.css", "-o", "dist/app.css", "--minify"], { stdio: "inherit" });
const result = await build({
  entryPoints: ["app.jsx"],
  bundle: true,
  format: "iife",
  jsx: "automatic",
  minify: true,
  write: false,
  define: { "process.env.NODE_ENV": '"production"' },
});
const css = await readFile("dist/app.css", "utf8");
const js = result.outputFiles[0].text.replaceAll(/<\/script/gi, "<\\/script");
await writeFile("dist/index.html", `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Fieldwork Analytics</title><style>${css}</style></head>
<body><div id="root"></div><script>${js}</script></body></html>`);
