# daemon-src.sh: sourced helper (POSIX sh): point RUNWISP_DIR at a checkout
# of the runwisp daemon repo.
#
# Only tooling that needs the daemon's *source* uses this: protocol regen
# (backend:gen-daemon: AsyncAPI spec + generator) and station:connect-daemon.
# The dashboard does not: @runwisp/ui and @runwisp/common come from pkg.pr.new.
#
#   RUNWISP_DIR set   -> your checkout, used as-is (never fetched or reset).
#   RUNWISP_DIR unset -> a managed shallow clone of RUNWISP_REF (default station)
#                        at <repo>/.cache/runwisp (gitignored): cloned on first
#                        use, refreshed to the ref's tip on later ones so a
#                        regen never silently reads a stale spec.
#
# Usage: . scripts/lib/daemon-src.sh && runwisp_daemon_src "<repo root>"
runwisp_daemon_src() {
    if [ -n "${RUNWISP_DIR:-}" ]; then
        [ -d "$RUNWISP_DIR" ] || { echo "RUNWISP_DIR=$RUNWISP_DIR does not exist" >&2; return 1; }
    else
        RUNWISP_DIR="$1/.cache/runwisp"
        _runwisp_ref="${RUNWISP_REF:-station}"
        if [ -d "$RUNWISP_DIR/.git" ]; then
            { git -C "$RUNWISP_DIR" fetch --quiet --depth 1 origin "$_runwisp_ref" &&
                git -C "$RUNWISP_DIR" checkout --quiet --force --detach FETCH_HEAD; } ||
                echo "warning: could not refresh $RUNWISP_DIR to $_runwisp_ref; using it as-is" >&2
        else
            echo "cloning runwisp daemon repo ($_runwisp_ref) into $RUNWISP_DIR ..." >&2
            git clone --quiet --depth 1 --branch "$_runwisp_ref" \
                https://github.com/runwisp/runwisp.git "$RUNWISP_DIR" || return 1
        fi
    fi
    export RUNWISP_DIR
}
