# RunWisp Station image: builds the dashboard, embeds it into the `station`
# binary, and ships that static binary on distroless/static. Postgres runs
# separately (RUNWISP_DATABASE_URL; see compose.yml).
#
#   podman build -t runwisp-station .        # or: docker build
#
# Release builds add --build-arg VERSION=vX.Y.Z (stamped into
# buildinfo.Version). Unstamped "dev" builds never run the update check.

ARG GO_VERSION=1.27.5

FROM docker.io/oven/bun:1.4.2 AS dash
WORKDIR /repo
# Workspace skeleton first so the dependency layer caches across source edits.
COPY package.json bun.lock bunfig.toml ./
COPY packages ./packages
COPY apps/dash ./apps/dash
RUN bun install --frozen-lockfile
# The dashboard's /docs pages import these from the repo root (src/lib/docs.ts).
COPY docs ./docs
COPY LICENSE ./
RUN cd apps/dash && bun run build

# The Go stage runs natively and cross-compiles, so a multi-arch build never
# runs the Go toolchain under emulation.
FROM --platform=$BUILDPLATFORM docker.io/library/golang:${GO_VERSION}-alpine AS build
WORKDIR /src
COPY apps/backend/go.mod apps/backend/go.sum ./
RUN go mod download
ARG TARGETOS TARGETARCH
COPY apps/backend/ ./
COPY --from=dash /repo/apps/dash/build/ ./internal/platform/webui/dist/
# Add the Go modules' licenses to the notices the dashboard build started.
COPY scripts/third-party-notices.sh /usr/local/bin/
RUN third-party-notices.sh . internal/platform/webui/dist/THIRD_PARTY_NOTICES.txt
ARG VERSION=dev
# CGO off: every dependency is pure Go, so the binary links statically.
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build \
        -trimpath \
        -ldflags="-s -w -X github.com/runwisp/station-backend/internal/platform/buildinfo.Version=${VERSION}" \
        -o /out/station \
        ./cmd/station \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian13:nonroot
# Lets license scanners (Trivy, Syft, Snyk) see the image's license.
LABEL org.opencontainers.image.licenses="LicenseRef-FCL-1.0-AGPLv3"
LABEL org.opencontainers.image.source="https://github.com/runwisp/station"
COPY --from=build /out/station /station
# Pre-created and owned by nonroot so a fresh named volume mounted here is
# writable.
COPY --from=build --chown=65532:65532 /out/data /data
ENV RUNWISP_DATA_DIR=/data
# Container logs end up in files and log pipelines, where ANSI color is noise.
# Unset NO_COLOR to get it back; RUNWISP_LOG_FORMAT=json for structured logs.
ENV NO_COLOR=1
EXPOSE 8787
USER nonroot:nonroot
HEALTHCHECK --interval=10s --timeout=5s --retries=3 --start-period=30s CMD ["/station", "healthcheck"]
ENTRYPOINT ["/station"]
