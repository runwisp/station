// Package buildinfo carries the release version stamped in at link time.
package buildinfo

// Version is the release tag. Release builds set it with
//
//	-ldflags "-X github.com/runwisp/station-backend/internal/platform/buildinfo.Version=v1.2.3"
//
// (the Dockerfile's VERSION build-arg). Source and dev builds keep "dev",
// which also keeps the update check silent.
var Version = "dev"
