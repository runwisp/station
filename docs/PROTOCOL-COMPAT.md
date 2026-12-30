# Protocol compatibility

Daemons ship from
[github.com/runwisp/runwisp](https://github.com/runwisp/runwisp), and upgrade
independently, so old and new daemons are connected at the same time and new
Station features must work with both.

The protocol is `runwisp.v1`, frozen as of Station's first public release, and
Station supports every daemon from 1.13.0 on. The source of truth for the wire
is the AsyncAPI spec in the daemon repo (`packages/asyncapi/asyncapi.yaml`);
this page covers the Station side. The wire is JSON, and the Go types in
`internal/protocol/daemon/` are generated from the spec; never hand-edit them.

## How v1 versions itself

- The major version is the WebSocket subprotocol. A daemon offers `runwisp.v1`
  in `Sec-WebSocket-Protocol`; Station accepts nothing else. A v2 would be
  offered next to v1, never instead of it. There is no version field in
  messages.
- Features decide what a daemon can do; its version doesn't. The daemon lists
  its features in `hello` as a map from name (`exec.shell`, `exec.container`,
  `agent.restart`, ...) to `{state, reason}`, and updates them with
  `agent:update`. `state` is `available`, `disabled` or `unavailable`; anything
  but `available` means the feature can't be used now. A feature names a
  capability (messages and fields), not a message type.
- Daemons older than 1.13.0 can't authenticate (see below), so they never
  connect.
- Every command gets exactly one `result`, or a stream that ends in one. That
  includes commands the receiver doesn't know: they get
  `result{error: unsupported}`.

## Authentication and encryption

The daemon sends no credentials with the upgrade. The first three frames are
text JSON, at most 4 KiB each (spec: Authentication):

1. `auth:init`: the org, the SHA-256 of the runner token (its lookup id), a
   nonce and an ML-KEM-768 encapsulation key.
2. `auth:challenge`: Station's nonce and the ML-KEM ciphertext.
3. `auth:proof`: an HMAC proving the daemon holds the token's key
   `K = HMAC-SHA256(token, "runwisp.v1 psk")`.

Session keys come from HKDF over `K` and the ML-KEM secret, salted with a
hash of frames 1 and 2. Every frame after that is binary AES-256-GCM, one
key per direction, the nonce a frame counter; a text frame or a frame that
fails to decrypt closes the connection. `hello` is the daemon's first
encrypted frame, and a `welcome` that decrypts proves Station knows `K`.
Station's API module keeps `K` sealed with a key derived from
`RUNWISP_AUTH_SECRET_KEY` and checks the proof (`runnerauth`); the hub never
sees `K`, only the session keys. A refusal before the keys exist is an
unencrypted goodbye, which the daemon only ever retries with backoff.

The golden vector `internal/protocol/daemon/testdata/vectors/auth.json`
(copied from the spec) pins the derivation in both repos.

## The rules

1. Adding a field is safe. Both sides ignore fields they don't know. A field
   the receiver must honour belongs to a feature, and the sender sets
   `requires: [feature]` on the command whenever the field is set; a receiver
   missing a required feature answers `unsupported` instead of half-doing it,
   or `forbidden` when it has the feature but it is disabled.
2. Adding a message type is safe. An unknown event is ignored; an unknown
   command is answered `unsupported`. A command Station depends on belongs to a
   feature: check the connection's feature set first
   (`wsserver.Command.Requires`, refused locally with a
   `*wsserver.FeatureError` before anything is sent), and treat the daemon's
   `unsupported` as the backstop. Surface the refusal to the caller (the
   restart, upgrade and service-control endpoints return each daemon's result).
3. Never remove, rename, retype or repurpose a field, a feature or an error
   code. Deprecate by no longer sending it; keep accepting it. Mark it
   deprecated in the AsyncAPI spec and say so in the changelog.
4. Enums are open unless the spec marks them CLOSED. The only closed one is an
   execution's `status` (`accepted`, `running`, `finished`); it never grows. An
   unknown value of an open enum is handled as the spec describes it: by the
   field next to it (an unknown `reason` on a finished `execution:update` maps
   by `isFailure` (`forwarder.finishedStatus`), an unknown error `code` by its
   `retryable`, an unknown goodbye `code` by its `retry`), as a named fallback
   value, shown as is (`EnvBase`, `ComposeMode`, `ComposePull`, `PortProtocol`,
   `HTTPBodyKind`, a `failures` entry's `EndReason`), or by refusing the
   command as `unsupported`. A `tasks:sync` never fails over one: a task of an
   unknown kind or spec type is left out (its stored row is kept), and every
   other unknown value takes its fallback.
5. Station drops support for a daemon version only with a new subprotocol
   major.

Station 1.0 is the one exception to rules 3 and 5: it stops accepting
everything deprecated during 0.x. Its release notes list what goes and the
oldest daemon it still supports, so operators can upgrade daemons first.
Until then, nothing deprecated is removed.

Change the AsyncAPI spec in the daemon repo first, then run
`RUNWISP_DIR=<daemon checkout> moon run backend:gen-daemon` and commit the
diff with the Station change. CI's `protocol-drift` job checks the committed
types against the daemon's `main` branch. Golden fixtures of every message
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
  org's) wait to be applied, and sends an unprompted `pong` every heartbeat
  interval meanwhile so the daemon doesn't time it out. If nothing applies
  for 5 minutes, Station closes it (`apply-stalled`) and the daemon resends
  after reconnecting.
- Station sets the session's pace in `welcome`: heartbeat interval and timeout,
  stats interval and the frame size limit (`RUNWISP_HUB_HEARTBEAT_INTERVAL`,
  `RUNWISP_HUB_HEARTBEAT_TIMEOUT`, `RUNWISP_HUB_STATS_INTERVAL`,
  `RUNWISP_HUB_MAX_FRAME_BYTES`), so they can be tuned without touching
  daemons. The timeout must exceed the interval, the interval must be at least
  1s, and the stats interval must be off or at least 1s.
- With `welcome.usageReports` set, a daemon with the feature `usage.report` sends
  `usage:report` every 10 minutes: what each task used, minute by minute. It
  keeps a report until Station answers, for up to 7 days, and Station ignores
  one it has, so a resend counts once. `usage:current` returns the report still
  being filled, for a viewer.
- A run's history is pulled with `usage:subscribe` (feature `usage.series`)
  when it has failed and while its chart is open, starting at the first chunk
  Station lacks.
- Station enforces the spec's bounds as the spec says: an oversized `hello`
  gets goodbye `protocol_error`, an oversized `agent:update` or
  `service:status` is dropped (a status's instance list is cut), a task of
  a `tasks:sync` past a bound (description, spec, `options.env`, schedules,
  instances) is left out like one of an unknown kind, and a sync of more
  than 10000 tasks is refused `invalid` as a whole. A station at its
  connection cap answers goodbye `limit_reached`.
- After `welcome` the daemon sends `agent:update` if its features changed
  since `hello`, then `tasks:sync` when Station lacks its catalog
  (`welcome.tasksSync` is not `none`). Its unacked execution updates and its
  services' status wait until that sync settles (succeeds, or fails with a
  non-retryable error), so Station knows every task before it hears of
  their runs; pending archive uploads follow. A sync refusal is retryable
  (`unavailable`, `busy`) only when a retry may pass, or the wait would
  stall the daemon's run reports.
- The catalog (`tasks:sync`, `hello.tasksHash`) is only the daemon's
  runwisp.toml tasks and services. The services Station declared
  (`service:apply`) are per install and reported in `hello.services`: on
  every connect Station re-applies the runner's services to that connection
  and sends it `service:remove` for any it lists that Station no longer has.
  Applying or removing one never triggers a `tasks:sync`. The reapply and
  every `service:*` command go through the work queue, one ordered stream
  per runner, so a busy connection delays them instead of losing them.
- A stop refused `busy` or retryable is sent again with backoff until the
  run's stop deadline.

## Where this lives in code

Paths are under `apps/backend/` unless they name the daemon repo.

| Concern | File |
| --- | --- |
| Subprotocol, hello/welcome, goodbye | `internal/services/hub/wsserver/handshake.go` |
| Authentication frames, encrypted channel | `internal/services/hub/wsserver/channel.go`, `internal/auth/runnerpsk/` |
| Proof check, sealed token keys | `internal/services/api/runnerauth/responder.go` |
| Commands, results, timeouts, `requires` gating | `internal/services/hub/wsserver/commands.go` |
| Update acks | `internal/services/hub/wsserver/ack.go` |
| Heartbeat, `agent:update`, `agent:stats` | `internal/services/hub/wsserver/heartbeat.go` |
| Execution updates, reason mapping | `internal/services/hub/forwarder/updates.go` |
| `tasks:sync` and `upload:request` relays | `internal/services/hub/forwarder/relays.go` |
| `usage:report` relay, `usage:current`, `usage:subscribe` | `internal/services/hub/forwarder/usage.go` |
| Dispatch and stop results | `internal/services/hub/router/router.go` |
| Re-apply on connect, `hello.services` removals | `internal/services/api/servicereconcile/consumer.go` |
| Wire-compat regression tests | `internal/protocol/daemon/codec_test.go` (+ `testdata/v1/`) |
