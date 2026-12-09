export const DAY_MS = 24 * 60 * 60 * 1000;

/** "1 run", "3 runs"; pass `many` for irregular plurals ("match", "matches"). */
export function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

const clockFormat = (options: Intl.DateTimeFormatOptions) =>
  new Intl.DateTimeFormat(undefined, {
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
    ...options,
  });
const todayFormat = clockFormat({ second: "2-digit" });
const thisYearFormat = clockFormat({ month: "short", day: "numeric" });
const olderFormat = clockFormat({
  year: "numeric",
  month: "short",
  day: "numeric",
});

/**
 * When a run started, on the viewer's clock and in their locale: "14:43:51"
 * today, "Dec 7, 14:43" earlier this year, "Dec 7, 2025, 14:43" before that.
 */
export function formatRunTime(
  date: string | number | Date,
  now: Date = new Date(),
): string {
  const d = new Date(date);
  if (d.toDateString() === now.toDateString()) return todayFormat.format(d);
  return (
    d.getFullYear() === now.getFullYear() ? thisYearFormat : olderFormat
  ).format(d);
}

/** "a, b and c"; past `max` names, "a, b, c and 4 more". */
export function nameList(names: string[], max = 3): string {
  const shown = names.length > max ? names.slice(0, max) : names.slice(0, -1);
  const rest = names.length > max ? `${names.length - max} more` : names.at(-1);
  return shown.length ? `${shown.join(", ")} and ${rest}` : (rest ?? "");
}
