import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";

import { defineConfig, type Plugin, type PluginOption } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import basicSsl from "@vitejs/plugin-basic-ssl";
import { paraglideVitePlugin } from "@inlang/paraglide-js";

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
    labDevice,
  ];

  if (useSSL) {
    plugins.push(basicSsl());
  }

  plugins.push(
    paraglideVitePlugin({
      project: command === "serve" ? devInlangProject(JETKVM_DEV_LOCALES) : inlangProject,
      outdir: "./localization/paraglide",
      outputStructure: command === "serve" ? "locale-modules" : "message-modules",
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
          manualChunks: id => {
            if (id.includes("node_modules")) {
              // Let Rolldown handle tesseract.js naturally via dynamic import
              // to avoid CommonJS/ESM interop issues across chunks
              if (id.includes("tesseract")) return;
              // Minified inside "vendor", the xterm addons can reference a
              // renamed identifier from another module (Rolldown 1.0.0-rc.12);
              // their own chunk keeps their names local.
              if (id.includes("@xterm")) return "xterm";
              return "vendor";
            }
            return null;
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
          }
        : undefined,
    },
    base: onDevice && command === "build" ? "/static" : "/",
  };
});
