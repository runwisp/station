export const STATION_RUN_STATUSES = [
  "ok",
  "err",
  "timeout",
  "dispatched",
  "running",
  "stopping",
  "stopped",
  "pending",
  "skip",
  "crashed",
] as const;

export type StationRunStatus = (typeof STATION_RUN_STATUSES)[number];

const TERMINAL_RUN_STATUSES: ReadonlySet<string> = new Set([
  "ok",
  "err",
  "timeout",
  "stopped",
  "skip",
  "crashed",
]);

export function isTerminalExecStatus(status: string): boolean {
  return TERMINAL_RUN_STATUSES.has(status);
}

/**
 * A run's short name: its number within its task (#42), or the end of
 * its id when it has none.
 */
export function runNumber(e: {
  id: string;
  taskCounter?: number | null;
}): string {
  return e.taskCounter
    ? `#${e.taskCounter}`
    : `#${e.id.slice(-8).toUpperCase()}`;
}
