// Package daemon holds the Go types generated from the daemon WebSocket
// AsyncAPI spec (packages/asyncapi/asyncapi.yaml in the runwisp daemon repo).
// This is the ONLY place daemon-WS message types may live (depguard-enforced:
// Hub is the only module permitted to import this package).
//
// The generator lives in the runwisp repo (packages/asyncapi/scripts/go.js,
// emitting one protocol.go with string-typed enums). Do not edit
// the generated *.go files; run `moon run backend:gen-daemon` to refresh.
package daemon

//go:generate sh ../../../scripts/gen-daemon-types.sh
