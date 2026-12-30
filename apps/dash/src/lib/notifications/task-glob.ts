/** A rule's task patterns, out of the comma-separated text it is stored as. */
export function parseTaskGlobs(glob: string): string[] {
    const parts = glob.split(",").map((g) => g.trim());
    return [...new Set(parts)].filter(Boolean);
}

/** The pattern for one task. A character that means something in a pattern (or
 * separates two) becomes ?, which matches it. */
export const taskNameGlob = (name: string) => name.replace(/[,*?[\\]/g, "?");

/** The pattern for what was typed in the task picker: as it is with a wildcard,
 * else every task starting with it. */
export const typedGlob = (q: string) => (/[*?]/.test(q) || !q.trim() ? q.trim() : `${q.trim()}*`);

/** Whether a rule's task patterns (comma-separated globs) match a task name.
 * ponytail: * and ? only, like the station's matchTaskGlobs minus [classes]. */
export function matchesTaskGlob(glob: string, name: string): boolean {
    const parts = parseTaskGlobs(glob);
    if (parts.length === 0) return true;
    return parts.some((g) => {
        const re = g
            .replace(/[.+^${}()|[\]\\]/g, "\\$&")
            .replace(/\*/g, ".*")
            .replace(/\?/g, ".");
        return new RegExp(`^${re}$`, "s").test(name);
    });
}
