export function isLongRunningTask(
  restartPolicy: string | undefined | null,
  concurrencyLimit: number | undefined | null,
): boolean {
  return restartPolicy === "always" && (concurrencyLimit ?? 1) <= 1;
}

// taskRef is how a task is named to users: task names repeat across runners
// (every WordPress box has a wp-cron), so the runner always comes with it.
export function taskRef(runnerId: string, name: string): string {
  return `${runnerId}/${name}`;
}
