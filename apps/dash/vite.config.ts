import adapter from "@sveltejs/adapter-static";
import { vitePreprocess } from "@sveltejs/vite-plugin-svelte";
import tailwindcss from "@tailwindcss/vite";
import { sveltekit } from "@sveltejs/kit/vite";
import { defineConfig, searchForWorkspaceRoot, type Plugin } from "vite";
import { existsSync, readdirSync, readFileSync, realpathSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";

// @runwisp/ui is normally a plain npm install inside this workspace. When
// `bun link`ed to a daemon-repo checkout it is a cross-repo symlink, and its
// CSS pulls @fontsource files from *that* repo's node_modules, outside this
// workspace root; without an explicit allow, vite 403s the font files.
const fsAllow = [searchForWorkspaceRoot(process.cwd())];
for (const rel of ["node_modules/@runwisp/ui", "../../node_modules/@runwisp/ui"]) {
    const uiPkg = fileURLToPath(new URL(rel, import.meta.url));
    if (existsSync(uiPkg)) fsAllow.push(resolve(realpathSync(uiPkg), "../.."));
}
if (process.env.RUNWISP_DASH_EXTRA_FS_ALLOW) {
    fsAllow.push(...process.env.RUNWISP_DASH_EXTRA_FS_ALLOW.split(":"));
}

// Forward API, SSE and the runner WebSocket (/api/v1/runner/ws) to the
// station. The dashboard calls the API on its own origin, as it does when the
// station serves it. Proxying the runner WS too lets a daemon use the dash dev
// server as its station URL in dev.
const apiTarget = process.env.RUNWISP_DEV_API_URL ?? "http://127.0.0.1:8787";

export default defineConfig({
    plugins: [
        thirdPartyNotices(),
        tailwindcss(),
        sveltekit({
            preprocess: vitePreprocess(),
            adapter: adapter({ fallback: "index.html" }),
            // DASH_ASSETS_URL (absolute, no trailing slash) loads the build's
            // files from another origin, e.g. a CDN holding a copy of build/.
            // index.html still comes from the station, whose CSP allows the
            // origin it finds in it. Unset: everything same-origin.
            // SvelteKit rejects anything but an absolute http(s) URL at build.
            paths: { assets: (process.env.DASH_ASSETS_URL ?? "") as "" | `https://${string}` },
        }),
    ],
    server: {
        host: "127.0.0.1",
        port: 5173,
        strictPort: true,
        hmr: {
            clientPort: 5173,
        },
        // Workspace root + a linked @runwisp/ui repo, plus extra allowed paths
        // via env.
        fs: { allow: fsAllow },
        proxy: {
            // Trailing slash: a bare "/api" prefix also catches the /api-tokens page.
            "/api/": {
                target: apiTarget,
                changeOrigin: false,
                ws: true,
            },
            // Signed log-archive URLs are path-only and live on the station.
            "/_obj": {
                target: apiTarget,
                changeOrigin: false,
            },
        },
    },
    // @runwisp/ui ships raw Svelte/TS source; prebundling it fails because
    // vite-plugin-svelte's optimizer compiles its .svelte.ts runes modules
    // without stripping the types. Serve it as source like a workspace package.
    optimizeDeps: {
        exclude: ["@runwisp/ui"],
    },
});
