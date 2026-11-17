function versionParts(v: string): number[] {
    return v
        .replace(/^v/, "")
        .split(/[.+-]/)
        .slice(0, 3)
        .map((n) => Number(n) || 0);
}

// Whether daemon version v is below than, by major.minor.patch.
export function isOlderVersion(v: string, than: string): boolean {
    const a = versionParts(v);
    const b = versionParts(than);
    for (let i = 0; i < 3; i++) if (a[i] !== b[i]) return a[i]! < b[i]!;
    return false;
}

// The newest of the given daemon versions; undefined when there are none.
export function newestVersion(versions: (string | undefined)[]): string | undefined {
    let max: string | undefined;
    for (const v of versions) if (v && (!max || isOlderVersion(max, v))) max = v;
    return max;
}
