#!/usr/bin/env sh
# gen-daemon-types.sh: regenerate internal/protocol/daemon from the
# canonical AsyncAPI spec in the runwisp repo.
#
# The spec + its Go generator (scripts/generate.js -> go.js, emitting a single
# protocol.go with string enums) live in the daemon repo. We shell
# out to its generator, copy the output, and rename the package.
#
# Point RUNWISP_DIR at your daemon checkout when editing the spec; unset, a
# managed clone of the daemon's station branch is used (RUNWISP_REF, see
# scripts/lib/daemon-src.sh).

set -eu

ROOT="$(cd "$(dirname "$0")/../../.." && pwd)"
. "$ROOT/scripts/lib/daemon-src.sh"
runwisp_daemon_src "$ROOT"
SRC="$RUNWISP_DIR/packages/asyncapi"
GEN="$RUNWISP_DIR/apps/runwisp/internal/generated/protocol"
OUT="$(cd "$(dirname "$0")/.." && pwd)/internal/protocol/daemon"

if [ ! -f "$SRC/asyncapi.yaml" ]; then
    echo "asyncapi.yaml not found at $SRC; set RUNWISP_DIR to the runwisp repo root" >&2
    exit 1
fi

# Run the daemon repo's generator in the asyncapi package.
(cd "$SRC" && bun install --silent && node scripts/generate.js)

if [ ! -d "$GEN" ]; then
    echo "expected generator output at $GEN; did the generate script change?" >&2
    exit 1
fi

# Hand-maintained files, never deleted or rewritten: doc.go, the wire
# type-tag constants (types.go), the stored-script conversion (spec.go) and
# the tests.
KEEP="doc.go types.go spec.go spec_test.go codec_test.go"
kept() {
    case " $KEEP " in *" $(basename "$1") "*) return 0 ;; esac
    return 1
}

mkdir -p "$OUT"
# Wipe every previously-generated .go file.
for f in "$OUT"/*.go; do
    kept "$f" || rm -f "$f"
done

# The spec's golden fixtures (one envelope per message type) are decoded by
# codec_test.go, so a spec change that breaks a shipped message fails here.
if [ -d "$SRC/fixtures" ]; then
    rm -rf "$OUT/testdata/v1"
    mkdir -p "$OUT/testdata/v1"
    cp "$SRC"/fixtures/*.json "$OUT/testdata/v1/"
fi
# The handshake's golden vector, checked by internal/auth/runnerpsk.
if [ -d "$SRC/vectors" ]; then
    rm -rf "$OUT/testdata/vectors"
    mkdir -p "$OUT/testdata/vectors"
    cp "$SRC"/vectors/*.json "$OUT/testdata/vectors/"
fi

cp "$GEN"/*.go "$OUT/"
# The runwisp repo emits `package protocol`; the Station uses `package daemon`.
# Use a portable sed invocation (BSD/GNU compatible).
for f in "$OUT"/*.go; do
    kept "$f" && continue
    # Generated files always start with `package protocol`. The generator
    # also stamps the daemon repo's GPL header, but these types derive from the
    # Apache-2.0 spec, so Station's copy carries the spec's license (see the
    # "Excluded" note in the root LICENSE and LICENSE-APACHE).
    sed -i.bak \
        -e 's/^package protocol$/package daemon/' \
        -e 's|^// SPDX-License-Identifier: GPL-3.0-or-later$|// SPDX-License-Identifier: Apache-2.0|' \
        "$f"
    rm -f "$f.bak"
done

gofmt -w "$OUT"

echo "wrote daemon types to $OUT"
