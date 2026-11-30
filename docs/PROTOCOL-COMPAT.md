# Evolving the Station ↔ daemon protocol safely

Daemons ship from [github.com/runwisp/runwisp](https://github.com/runwisp/runwisp),
upgrade independently, and stay in the field for a long time. At any moment
**old and new daemons are connected at the same time**, and new Station
features must keep working against daemons nobody can retrofit.

The protocol is `runwisp.v1`, frozen as of Station's first public release,
and Station supports every daemon from 1.12 on. The source of truth for the
wire is the AsyncAPI spec in the daemon repo
(`packages/asyncapi/asyncapi.yaml`); this doc is the Station-side companion.
The wire is JSON, and the Go types in `internal/protocol/daemon/` are
generated from the spec; never hand-edit them.

## How v1 versions itself

- **The major version is the WebSocket subprotocol.** A daemon offers
  `runwisp.v1` in `Sec-WebSocket-Protocol`; Station accepts nothing else. A
  v2 would be offered next to v1, never instead of it. There is no version
  field in messages.
- **Everything else is a feature.** The daemon lists its features in `hello`
  (`exec.shell`, `exec.container`, `agent.restart`, ...), each with
  `{available, reason}`, and updates them with `agent:update`. A feature names
  a capability (messages and fields), not a message type.
- **Every command gets exactly one `result`**, or a stream that ends in one.
  That includes commands the receiver doesn't know: they get
  `result{error: unsupported}`, not silence.

## The rules

1. **Adding a field is safe.** Both sides ignore fields they don't know. A
   field the receiver **must** honour belongs to a feature, and the sender
   sets `requires: [feature]` on the command whenever the field is set; a
   receiver missing a required feature answers `unsupported` instead of
   half-doing it.
2. **Adding a message type is safe.** An unknown event is ignored; an unknown
   command is answered `unsupported`. A command Station depends on belongs to
   a feature: check the connection's feature set first
   (`wsserver.Command.Requires`, refused locally with a `*wsserver.FeatureError`
   before anything is sent), and treat the daemon's `unsupported` as the
   backstop. Surface the refusal to the caller (the restart, upgrade and
   service-control endpoints return each daemon's result).
3. **Never remove, rename, retype or repurpose a field, a feature or an error
   code.** Deprecate by no longer sending it; keep accepting it. Mark it
   deprecated in the AsyncAPI spec and say so in the changelog.
4. **Enums are open unless documented as closed.** The closed ones are
   `status`, `isFailure`, `retry` and `retryable`; they never grow.
   An unknown value of an open enum falls back to the closed field next to
   it: an unknown `reason` on a finished `execution:update` maps by
   `isFailure` (`forwarder.finishedStatus`), and an unknown error `code` is
   handled by its `retryable`.
5. **Station drops support for a daemon version only with a new subprotocol
   major.**

Station 1.0 is the one exception to rules 3 and 5: it stops accepting
everything deprecated during 0.x. Its release notes list what goes and the
oldest daemon it still supports, so operators can upgrade daemons first.
Until then, nothing deprecated is removed.

Change the AsyncAPI spec in the daemon repo first, then run
`RUNWISP_DIR=<daemon checkout> moon run backend:gen-daemon` and commit the
diff with the Station change. CI's `protocol-drift` job checks the committed
types against the daemon's `station` branch. Golden fixtures of every message
(`internal/protocol/daemon/testdata/v1/`) pin the wire shapes Station reads
and writes.

## Delivery and pacing

- Execution updates are sequenced by the daemon and kept until Station acks
  them. Station sends `ack{seq}` (cumulative, batched about once a second)
  only after the scheduler has written the update to the database
  (`events.execution.report.done`), and also acks updates it can never apply
  (malformed, or a status it can't read), since a resend would fail the same
  way. Updates are applied idempotently, so a resend after a reconnect is
  harmless.
- A connection stops reading while 1024 of its updates (or 4096 of its
  org's) wait to be applied. If nothing applies for 5 minutes, Station
  closes it (`apply-stalled`) and the daemon resends after reconnecting.
- Station sets the session's pace in `welcome`: heartbeat interval and
  timeout, stats interval and the frame size limit
  (`RUNWISP_HUB_HEARTBEAT_INTERVAL`, `RUNWISP_HUB_HEARTBEAT_TIMEOUT`,
  `RUNWISP_HUB_STATS_INTERVAL`, `RUNWISP_HUB_MAX_FRAME_BYTES`), so they can be
  tuned without touching daemons.
- After `welcome` the daemon resends its unacked updates, its services'
  status, and its task catalog when `welcome.tasksSync` is not `none`.

## Where this lives in code

Paths are under `apps/backend/` unless they name the daemon repo.

| Concern | File |
| --- | --- |
| Subprotocol, hello/welcome, goodbye | `internal/services/hub/wsserver/handshake.go` |
| Commands, results, timeouts, `requires` gating | `internal/services/hub/wsserver/commands.go` |
| Update acks | `internal/services/hub/wsserver/ack.go` |
| Heartbeat, `agent:update`, `agent:stats` | `internal/services/hub/wsserver/heartbeat.go` |
| Execution updates, reason mapping | `internal/services/hub/forwarder/updates.go` |
| `tasks:sync` and `upload:request` relays | `internal/services/hub/forwarder/relays.go` |
| Dispatch and stop results | `internal/services/hub/router/router.go` |
| Wire-compat regression net | `internal/protocol/daemon/codec_test.go` (+ `testdata/v1/`) |
