// alreadyReported reports whether the dashboard's API client already toasted
// this failure (5xx, 401/403, unreachable server; see the dash's
// lib/api/errors.ts, which sets `reported`). A catch that toasts skips it,
// so one failure shows one toast.
export function alreadyReported(err: unknown): boolean {
  return (
    typeof err === "object" &&
    err !== null &&
    (err as { reported?: unknown }).reported === true
  );
}
