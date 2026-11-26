#!/usr/bin/env bash
# Build the Svelte dashboard (static SPA) and stage it into the Go embed dir
# (apps/backend/internal/platform/webui/dist) so the station binary serves its
# own UI: one port, same origin, no CORS. Driven by `moon run
# backend:build-ui`, which caches this on the dash sources, so a no-op relaunch
# skips it entirely. (It can't just depend on dash:build: dash already depends
# on backend via gen-api, and a backend→dash task dep would cycle the project
# graph.) Needs `bun install` done (@runwisp/ui comes from pkg.pr.new).
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
dist="$root/apps/backend/internal/platform/webui/dist"

echo "==> building dashboard (static SPA)"
bun --filter @runwisp/dash build

echo "==> copying into internal/platform/webui/dist"
rm -rf "$dist"
mkdir -p "$dist"
cp -R "$root/apps/dash/build/." "$dist/"
# Keep the tracked placeholder so a later git-clean/checkout still compiles.
touch "$dist/.gitkeep"

echo "==> dashboard ready ($(find "$dist" -type f | wc -l | tr -d ' ') files)"
