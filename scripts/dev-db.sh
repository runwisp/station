#!/bin/sh
# Starts the dev Postgres the dev loop and the backend tests use: a postgres:18
# container on 127.0.0.1:55432 (user, password and database "station"), data in
# the runwisp-station-dev-pg volume. Idempotent: reuses a running container and
# restarts a stopped one. Uses podman when present, else docker.
#
#   dev station: postgres://station:station@127.0.0.1:55432/station?sslmode=disable
#   tests:       postgres://station:station@127.0.0.1:55432/postgres?sslmode=disable
#
# Wipe it with: podman rm -f runwisp-station-dev-pg && podman volume rm runwisp-station-dev-pg
set -eu

name=runwisp-station-dev-pg
if command -v podman >/dev/null 2>&1; then rt=podman
elif command -v docker >/dev/null 2>&1; then rt=docker
else echo "dev-db: need podman or docker (or set RUNWISP_DATABASE_URL / RUNWISP_TEST_DATABASE_URL)" >&2; exit 1
fi

state=$($rt inspect -f '{{.State.Running}}' "$name" 2>/dev/null || true)
case "$state" in
  true) ;;
  false) $rt start "$name" >/dev/null ;;
  *)
    # Station needs the C collation (pgdb.CheckDatabase).
    $rt run -d --name "$name" \
      -p 127.0.0.1:55432:5432 \
      -e POSTGRES_USER=station -e POSTGRES_PASSWORD=station -e POSTGRES_DB=station \
      -e POSTGRES_INITDB_ARGS="--locale=C --encoding=UTF8" \
      -v runwisp-station-dev-pg:/var/lib/postgresql \
      docker.io/library/postgres:18 >/dev/null
    ;;
esac

# Probe over TCP: during first-run init the image's temporary server listens
# only on its socket, so TCP answering means init is done.
for _ in $(seq 1 60); do
  $rt exec "$name" pg_isready -q -h 127.0.0.1 -U station -d station && exit 0
  sleep 1
done
echo "dev-db: $name did not become ready; see '$rt logs $name'" >&2
exit 1
