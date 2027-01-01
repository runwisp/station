import type { SecretPatch, SecretRef, Task } from "./types.js";

/**
 * One row of the env editor: a plain variable or a secret.
 *
 * - plain: secret false. With sealedFrom, a saved secret the user unlocked
 *   (Cancel puts it back).
 * - new secret: secret true, no sealedFrom.
 * - saved secret: secret true, sealedFrom (its saved name; a rename keeps it).
 * - replacing: a saved secret with replace set; value is the new value.
 * - toml: from the daemon's runwisp.toml, read-only.
 */
export type EnvRow = {
    key: string;
    value: string;
    secret: boolean;
    sealedFrom?: string;
    replace?: boolean;
    /** The user set the lock; auto-lock leaves the row alone from then on. */
    lockTouched?: boolean;
    source?: "toml";
};

/** An env map, the saved secrets and an unsaved patch over them as editor rows. */
export function toEnvRows(
    env: Record<string, string> | null | undefined,
    secrets?: SecretRef[] | null,
    patch?: SecretPatch | null,
): EnvRow[] {
    const rows: EnvRow[] = Object.entries(env ?? {}).map(([key, value]) => ({
        key,
        value: String(value),
        secret: false,
    }));
    const p = patch ?? {};
    const saved = new Set<string>();
    for (const s of secrets ?? []) {
        if (s.source === "toml") continue;
        saved.add(s.name);
        const e = p[s.name];
        if (e === undefined)
            rows.push({ key: s.name, value: "", secret: true, sealedFrom: s.name });
        else if (e && "value" in e)
            rows.push({
                key: s.name,
                value: e.value,
                secret: true,
                sealedFrom: s.name,
                replace: true,
                lockTouched: true,
            });
    }
    for (const [key, e] of Object.entries(p)) {
        if (!e) continue;
        if ("copyFrom" in e) rows.push({ key, value: "", secret: true, sealedFrom: e.copyFrom });
        else if (!saved.has(key))
            rows.push({ key, value: e.value, secret: true, lockTouched: true });
    }
    for (const s of secrets ?? []) {
        if (s.source === "toml")
            rows.push({ key: s.name, value: "", secret: true, source: "toml" });
    }
    return rows;
}

/**
 * Editor rows as the env map and the secret patch a save sends. Blank keys
 * are dropped, a later row wins (envRowErrors keeps such rows from being
 * saved), toml rows are never sent. savedSecrets are
 * the station secrets the rows were built from.
 */
export function fromEnvRows(
    rows: EnvRow[],
    savedSecrets: Iterable<string> = [],
): { env: Record<string, string>; secrets: SecretPatch } {
    const last = new Map<string, EnvRow>();
    for (const row of rows) {
        const key = row.key.trim();
        if (key && !row.source) last.set(key, row);
    }
    const env: Record<string, string> = {};
    const secrets: SecretPatch = {};
    for (const [key, row] of last) {
        if (!row.secret) env[key] = row.value;
        else if (!row.sealedFrom || row.replace) secrets[key] = { value: row.value };
        else if (row.sealedFrom !== key) secrets[key] = { copyFrom: row.sealedFrom };
    }
    for (const name of savedSecrets) {
        if (!last.get(name)?.secret) secrets[name] = null;
    }
    return { env, secrets };
}

/** Why each row can't be saved, by index; undefined where it can. */
export function envRowErrors(rows: EnvRow[]): (string | undefined)[] {
    const names = new Set<string>();
    return rows.map((row) => {
        if (row.source) return undefined;
        const key = row.key.trim();
        // A row just added is blank; it isn't a variable yet.
        if (!key) return row.value || row.sealedFrom ? "Needs a name" : undefined;
        if (names.has(key)) return "Already used";
        names.add(key);
        return undefined;
    });
}

/** The first of envRowErrors as one line; null when there is none. */
export function envProblem(rows: EnvRow[]): string | null {
    const errors = envRowErrors(rows);
    const i = errors.findIndex(Boolean);
    return i < 0 ? null : `${rows[i]!.key.trim() || "Environment variable"}: ${errors[i]}`;
}

/** The station secrets' names: what fromEnvRows compares against. */
export const savedSecretNames = (secrets: SecretRef[] | null | undefined): string[] =>
    (secrets ?? []).filter((s) => s.source !== "toml").map((s) => s.name);

/** What the patch now holds beyond the one sent, whose changes are saved. */
export const patchSince = (sent: SecretPatch = {}, now: SecretPatch = {}): SecretPatch =>
    Object.fromEntries(
        Object.entries(now).filter(([k, e]) => JSON.stringify(e) !== JSON.stringify(sent[k])),
    );

/** A patch as text equal for equal patches; an empty patch equals none. */
export function canonPatch(patch: SecretPatch | null | undefined): string {
    const keys = Object.keys(patch ?? {}).sort();
    return keys.length ? JSON.stringify(keys.map((k) => [k, patch![k]])) : "null";
}

const SECRET_WORDS = new Set([
    "PASSWORD",
    "PASSWD",
    "PASS",
    "SECRET",
    "TOKEN",
    "KEY",
    "APIKEY",
    "PRIVATE",
    "CREDENTIAL",
    "CREDENTIALS",
    "AUTH",
    "DSN",
    "SALT",
]);
const URL_CREDENTIALS = /[a-z][a-z0-9+.-]*:\/\/[^\s/@:]*:[^\s/@]+@/i;

/** Whether a variable looks like it holds a secret, by its name's words or its value. */
export function looksSecret(name: string, value: string): boolean {
    return (
        name
            .toUpperCase()
            .split("_")
            .some((w) => SECRET_WORDS.has(w)) ||
        URL_CREDENTIALS.test(value) ||
        value.trimStart().startsWith("-----BEGIN")
    );
}

/** Locks or unlocks a row by looksSecret, unless the user set its lock or it's a saved secret. */
export function autoLock(row: EnvRow): EnvRow {
    if (!row.lockTouched && !row.sealedFrom && !row.source)
        row.secret = looksSecret(row.key.trim(), row.value);
    return row;
}

const DOTENV_LINE = /^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=(.*)$/;
const ESCAPES: Record<string, string> = { n: "\n", r: "\r", t: "\t" };

// The index of the quote closing a quoted value, -1 when there is none.
function closingQuote(s: string, q: string): number {
    for (let i = 0; i < s.length; i++) {
        if (q === '"' && s[i] === "\\") i++;
        else if (s[i] === q) return i;
    }
    return -1;
}

/**
 * The KEY=value lines of a .env text; null when it has none. Lines that
 * aren't one (comments, blanks, prose) are skipped.
 */
export function parseDotenv(text: string): { key: string; value: string }[] | null {
    const lines = text.split(/\r?\n/);
    const out: { key: string; value: string }[] = [];
    for (let i = 0; i < lines.length; i++) {
        const m = DOTENV_LINE.exec(lines[i]!);
        if (!m) continue;
        const [, key, raw] = m as unknown as [string, string, string];
        const rest = raw.trimStart();
        const q = rest[0];
        let value: string | undefined;
        if (q === '"' || q === "'") {
            // A quoted value may run over several lines (a PEM key).
            let body = rest.slice(1);
            let j = i;
            let end = closingQuote(body, q);
            while (end < 0 && j + 1 < lines.length) {
                body += "\n" + lines[++j];
                end = closingQuote(body, q);
            }
            if (end >= 0) {
                value = body.slice(0, end);
                if (q === '"') value = value.replace(/\\(.)/g, (_, c) => ESCAPES[c] ?? c);
                i = j;
            }
        }
        // Unquoted (or never closed): up to an inline " #" comment.
        value ??= raw.replace(/\s+#.*$/, "").trim();
        out.push({ key, value });
    }
    return out.length ? out : null;
}

/**
 * The rows after pasting a .env text into row at's name; null when the text
 * isn't one. A name already in the rows gets the new value; new names go in
 * at the row (replacing it while blank). Auto-lock applies to each.
 */
export function pasteDotenv(rows: EnvRow[], at: number, text: string): EnvRow[] | null {
    const entries = parseDotenv(text);
    if (!entries) return null;
    const out = [...rows];
    const added: EnvRow[] = [];
    for (const { key, value } of entries) {
        const i = out.findLastIndex((r) => !r.source && r.key.trim() === key);
        if (i >= 0) {
            const r = { ...out[i]!, value };
            if (r.secret && r.sealedFrom) r.replace = true;
            out[i] = autoLock(r);
            continue;
        }
        const a = added.find((r) => r.key === key);
        if (a) autoLock(Object.assign(a, { value }));
        else added.push(autoLock({ key, value, secret: false }));
    }
    const target = out[at];
    const blank = !!target && !target.key.trim() && !target.value && !target.sealedFrom;
    out.splice(blank ? at : at + 1, blank ? 1 : 0, ...added);
    return out;
}

/** Every variable a run gets from the editor's values, for ${NAME} completion. */
export function variableNames(
    env: Record<string, string> | null | undefined,
    secrets: SecretRef[] | null | undefined,
    patch: SecretPatch | null | undefined,
    params?: Task["inputDefinition"],
): { name: string; secret: boolean }[] {
    const out = new Map<string, boolean>();
    for (const s of secrets ?? []) if (patch?.[s.name] !== null) out.set(s.name, true);
    for (const [k, e] of Object.entries(patch ?? {})) if (e) out.set(k, true);
    for (const k of Object.keys(env ?? {})) out.set(k, false);
    for (const [k, p] of Object.entries(params ?? {})) if (p.kind === "env") out.set(k, false);
    return [...out]
        .map(([name, secret]) => ({ name, secret }))
        .sort((a, b) => a.name.localeCompare(b.name));
}
