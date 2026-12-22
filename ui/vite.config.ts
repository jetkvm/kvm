import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";

import { paraglideVitePlugin } from "@inlang/paraglide-js";
import tailwindcss from "@tailwindcss/vite";
import basicSsl from "@vitejs/plugin-basic-ssl";
import react from "@vitejs/plugin-react";
import { defineConfig, type Plugin, type PluginOption } from "vite";

declare const process: {
  env: {
    JETKVM_PROXY_URL: string;
    JETKVM_DEV_LOCALES?: string;
    USE_SSL: string;
  };
};

const inlangProject = "./localization/jetKVM.UI.inlang";

function devInlangProject(locales = "en") {
  if (locales === "all") return inlangProject;
  const settings = JSON.parse(readFileSync(`${inlangProject}/settings.json`, "utf8"));
  const wanted = [...new Set([settings.baseLocale, ...locales.split(",")])];
  const project = "./node_modules/.cache/jetKVM.UI.dev.inlang";
  mkdirSync(project, { recursive: true });
  writeFileSync(
    `${project}/settings.json`,
    JSON.stringify({
      ...settings,
      locales: wanted,
      languageTags: wanted,
      "plugin.inlang.messageFormat": {
        pathPattern: resolve("./localization/messages/{locale}.json"),
      },
    }),
  );
  return project;
}

const compiledMessagesWithoutSourcemaps: Plugin = {
  name: "jetkvm:compiled-messages-without-sourcemaps",
  apply: "serve",
  enforce: "post",
  transform(code, id) {
    if (id.includes("/localization/paraglide/")) return { code, map: { mappings: "" } };
  },
};

let base = "/";
const oneLanguagePerPage: Plugin = {
  name: "jetkvm:one-language-per-page",
  apply: "build",
  enforce: "pre",
  configResolved(config) {
    base = config.base;
  },
  load(id) {
    if (/\/localization\/paraglide\/messages\/[a-z-]+\.js$/.test(id)) {
      const index = readFileSync(resolve(id, "../_index.js"), "utf8");
      const renamed = index.match(/^export \{ \w+ as "\w+" \}/gm) ?? [];
      return [readFileSync(id, "utf8"), ...renamed].join("\n");
    }
    if (!id.endsWith("/localization/paraglide/messages.js")) return;
    const { locales } = JSON.parse(readFileSync(`${inlangProject}/settings.json`, "utf8"));
    const loaders = locales.map(
      (locale: string) => `${JSON.stringify(locale)}: () => import("./messages/${locale}.js")`,
    );
    return `import { getLocale } from "./runtime.js";
const loaders = { ${loaders.join(", ")} };
export let m;
export const ready = loaders[getLocale()]().then(messages => { m = messages; });`;
  },
  transformIndexHtml: (_html, { bundle }) =>
    Object.values(bundle ?? {})
      .filter(chunk => chunk.type === "chunk" && chunk.name === "main")
      .map(chunk => ({
        tag: "link",
        attrs: { rel: "modulepreload", crossorigin: true, href: base + chunk.fileName },
        injectTo: "head" as const,
      })),
};

const mainModule = resolve("./src/main.tsx");
const entryModules =
  /paraglide\/(messages|runtime|registry)\.js|preload-helper|commonjsHelpers|^\0rolldown/;
const staticImports = new Set<string>();

function collectStaticImports(
  id: string,
  getModuleInfo: (id: string) => { importedIds: readonly string[] } | null,
) {
  if (staticImports.has(id) || entryModules.test(id)) return;
  staticImports.add(id);
  getModuleInfo(id)?.importedIds.forEach(next => collectStaticImports(next, getModuleInfo));
}

const labDevice: Plugin = {
  name: "jetkvm:lab-device",
  apply: "serve",
  transformIndexHtml: (_html, { path }) =>
    path === "/index.html"
      ? [
          {
            tag: "script",
            attrs: { type: "module", src: "/src/lab/device/install.ts" },
            injectTo: "head-prepend",
          },
        ]
      : [],
};

export default defineConfig(({ mode, command }) => {
  const isCloud = mode.indexOf("cloud") !== -1;
  const onDevice = mode === "device";
  const { JETKVM_PROXY_URL, JETKVM_DEV_LOCALES, USE_SSL } = process.env;
  const useSSL = USE_SSL === "true";
  const deviceProxy = { target: JETKVM_PROXY_URL, changeOrigin: false };

  const plugins: PluginOption[] = [
    tailwindcss(),
    react(),
    compiledMessagesWithoutSourcemaps,
    oneLanguagePerPage,
    labDevice,
  ];

  if (useSSL) {
    plugins.push(basicSsl());
  }

  plugins.push(
    paraglideVitePlugin({
      project: command === "serve" ? devInlangProject(JETKVM_DEV_LOCALES) : inlangProject,
      outdir: "./localization/paraglide",
      outputStructure: "locale-modules",
      cookieName: "JETKVM_LOCALE",
      strategy: ["cookie", "baseLocale"],
    }),
  );

  return {
    plugins,
    resolve: {
      tsconfigPaths: true,
    },
    assetsInclude: ["**/*.woff2"],
    build: {
      outDir: isCloud ? "dist" : "../static",
      rolldownOptions: {
        treeshake: {
          manualPureFunctions: ["console.debug"],
        },
        output: {
          manualChunks: (id, { getModuleInfo }) => {
            if (id.includes("@xterm")) return "xterm";
            if (entryModules.test(id)) return "entry";
            if (staticImports.size === 0) collectStaticImports(mainModule, getModuleInfo);
            return staticImports.has(id) ? "main" : null;
          },
          assetFileNames: "assets/immutable/[name]-[hash][extname]",
          chunkFileNames: "assets/immutable/[name]-[hash].js",
          entryFileNames: "assets/immutable/[name]-[hash].js",
        },
      },
    },
    server: {
      host: "0.0.0.0",
      fs: { allow: [".", "../internal/keyboard/layouts"] },
      proxy: JETKVM_PROXY_URL
        ? {
            "/me": deviceProxy,
            "^/device(/|$)": deviceProxy,
            "/webrtc": deviceProxy,
            "/auth": deviceProxy,
            "/storage": deviceProxy,
            "/cloud": deviceProxy,
            "/developer": deviceProxy,
            "/serial/ws": { ...deviceProxy, ws: true },
          }
        : undefined,
    },
    base: onDevice && command === "build" ? "/static" : "/",
  };
});
