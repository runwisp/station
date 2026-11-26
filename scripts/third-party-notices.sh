#!/bin/sh
# Append the licenses of the Go modules compiled into the station binary (and
# Go's own) to the dashboard's THIRD_PARTY_NOTICES.txt, which the vite build
# started with the bundled npm packages. Release builds only: go-licenses is
# fetched over the network.
#
#   scripts/third-party-notices.sh <backend dir> <notices file>
set -eu

backend=$1
notices=$(realpath "$2")
tpl=$(mktemp)
trap 'rm -f "$tpl"' EXIT
cat > "$tpl" <<'TPL'
{{ range . }}
================================================================================
{{ .Name }} {{ .Version }} ({{ .LicenseName }})
================================================================================
{{ .LicenseText }}
{{ end }}
TPL

cd "$backend"
{
    printf '\n================================================================================\n'
    printf 'Go %s (BSD-3-Clause)\n' "$(go env GOVERSION)"
    printf '================================================================================\n'
    cat "$(go env GOROOT)/LICENSE"
    go run github.com/google/go-licenses/v2@v2.0.1 report ./cmd/station \
        --template "$tpl" --ignore github.com/runwisp/station-backend
} >> "$notices"
