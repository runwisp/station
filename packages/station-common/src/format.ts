export const DAY_MS = 24 * 60 * 60 * 1000;

/** "1 run", "3 runs"; pass `many` for irregular plurals ("match", "matches"). */
export function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}
