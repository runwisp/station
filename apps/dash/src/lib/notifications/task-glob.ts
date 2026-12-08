/** Whether a rule's task patterns (comma-separated globs) match a task name.
 * ponytail: * and ? only, like the station's path.Match minus [classes]. */
export function matchesTaskGlob(glob: string, name: string): boolean {
    const parts = glob
        .split(",")
        .map((g) => g.trim())
        .filter(Boolean);
    if (parts.length === 0) return true;
    return parts.some((g) => {
        const re = g
            .replace(/[.+^${}()|[\]\\]/g, "\\$&")
            .replace(/\*/g, "[^/]*")
            .replace(/\?/g, "[^/]");
        return new RegExp(`^${re}$`).test(name);
    });
}
