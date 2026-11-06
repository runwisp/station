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

// Emits THIRD_PARTY_NOTICES.txt into the client build: every npm package that
// ends up in the bundle, with its license text. Release builds append the Go
// dependencies (scripts/third-party-notices.sh); the station serves the file.
function thirdPartyNotices(): Plugin {
    return {
        name: "third-party-notices",
        apply: "build",
        generateBundle(_, bundle) {
            if (this.environment.name !== "client") return;
            const dirs = new Set<string>();
            // Code chunks list their modules; fonts and other assets their sources.
            for (const out of Object.values(bundle)) {
                const ids = out.type === "chunk" ? out.moduleIds : out.originalFileNames;
                for (const id of ids) {
                    const m = /^.*\/node_modules\/(?:@[^/]+\/)?[^/]+/.exec(id.replace(/^\0/, ""));
                    if (m) dirs.add(m[0]);
                }
            }
            const entries = new Map<string, string>();
            for (const dir of dirs) {
                const pkg = JSON.parse(readFileSync(`${dir}/package.json`, "utf8"));
                if (pkg.name.startsWith("@runwisp/")) continue;
                const file = readdirSync(dir).find((f) => /^(licen[cs]e|copying)/i.test(f));
                const text = file ? readFileSync(`${dir}/${file}`, "utf8").trim() : "";
                const head = `${pkg.name} ${pkg.version} (${pkg.license ?? "see package"})`;
                entries.set(head, `${"=".repeat(80)}\n${head}\n${"=".repeat(80)}\n${text}\n`);
            }
            const body = [...entries].sort(([a], [b]) => a.localeCompare(b)).map(([, e]) => e);
            this.emitFile({
                type: "asset",
                fileName: "THIRD_PARTY_NOTICES.txt",
                source: `RunWisp Station includes the following third-party software.\n\n${body.join("\n")}`,
            });
        },
    };
}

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
