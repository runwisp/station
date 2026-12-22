import { MACROS, validCron } from "./schedule.js";

export const SETUP_KINDS = [
    { id: "cron", label: "Crontab" },
    { id: "shell", label: "Shell script" },
    { id: "systemd", label: "systemd" },
    { id: "k8s", label: "Kubernetes" },
    { id: "ps", label: "PowerShell" },
    { id: "url", label: "Just the URL" },
] as const;
export type SetupKind = (typeof SETUP_KINDS)[number]["id"];

/** The station's rule for a check-in's name; "new" is this page. */
export const validName = (s: string) => /^[a-z0-9][a-z0-9._-]{0,63}$/.test(s) && s !== "new";

/** What's typed or read, as close to a valid name as it gets. */
export const slug = (s: string) =>
    s
        .toLowerCase()
        .replace(/[^a-z0-9_.-]+/g, "-")
        .replace(/^[-._]+/, "")
        .slice(0, 60);

// Words of a command that aren't the job: users, wrappers, interpreters.
const SKIP =
    /^(root|www-data|sudo|nice|ionice|chronic|flock|timeout|env|bash|sh|zsh|php[\d.]*|python[\d.]*|perl|ruby|node|docker|exec|run|-.*|\d+|.*=.*)$/;
// Programs whose first argument says which job it is.
const RUNNERS = /^(artisan|console|manage|rake|npm|bun|make|restic|borg|certbot|apt|apt-get)$/;

/** A job's name from its command: the script or program that does the work. */
export function nameFrom(cmd: string): string {
    const words =
        cmd
            .split(/&&|;|\|/)
            .map((s) => s.trim())
            .find((s) => s && !/^(cd|export|source|\.)\s/.test(s))
            ?.split(/\s+/) ?? [];
    const last = (w: string) => w.split("/").pop() ?? "";
    const i = Math.max(
        0,
        words.findIndex((w) => !SKIP.test(last(w)) && !w.endsWith(".lock")),
    );
    const base = last(words[i] ?? "").replace(/\.(sh|py|php|pl|rb|js|ts|bash)$/, "");
    const arg = words[i + 1] ?? "";
    const named = RUNNERS.test(base) && /^[a-z][\w:-]*$/.test(arg) ? `${base}-${arg}` : base;
    const name = slug(named) || "job";
    return name === "new" ? "new-job" : name;
}

export type TabLine = {
    raw: string;
    bad?: boolean;
    job?: { cron: string; name: string; timezone: string };
};

/**
 * Reads a pasted crontab. Comments, variables, @reboot and lines that already
 * ping pass through untouched. CRON_TZ is the zone of the lines under it.
 */
export function parseCrontab(text: string): TabLine[] {
    const used = new Map<string, number>();
    let timezone = "";
    return text.split("\n").map((raw): TabLine => {
        const line = raw.trim();
        const tz = /^CRON_TZ\s*=\s*["']?([\w/+-]+)/.exec(line);
        if (tz) timezone = tz[1];
        if (!line || line.startsWith("#") || /^\w+\s*=/.test(line)) return { raw };
        if (/\/ping\/rwping_/.test(line) || /^@reboot\s/.test(line)) return { raw };
        const m = /^(@\w+|\S+\s+\S+\s+\S+\s+\S+\s+\S+)\s+(\S.*)$/.exec(line);
        const cron = m && (MACROS[m[1]] ?? m[1].replace(/\s+/g, " "));
        if (!cron || !validCron(cron)) return { raw, bad: true };
        const base = nameFrom(m[2]);
        const n = (used.get(base) ?? 0) + 1;
        used.set(base, n);
        return { raw, job: { cron, name: n > 1 ? `${base}-${n}` : base, timezone } };
    });
}

// Where a crontab line's command ends: at a trailing comment, or at a bare %,
// after which cron feeds the rest to the command as input.
function commandEnd(line: string): number {
    let quote = "";
    for (let i = 0; i < line.length; i++) {
        const c = line[i];
        if (c === "\\") i++;
        else if (c === "%") return i;
        else if (quote) quote = c === quote ? "" : quote;
        else if (c === '"' || c === "'") quote = c;
        else if (c === "#" && /\s/.test(line[i - 1] ?? "")) return i;
    }
    return line.length;
}

/** A crontab line with the ping after its command, split around what's added. */
export function addPing(
    raw: string,
    ping: string,
): { before: string; added: string; after: string } {
    const line = raw.trimEnd();
    const end = commandEnd(line);
    // "; curl" can't follow a separator the line already ends in. An escaped one
    // (find -exec … \;) belongs to the command.
    const before = line.slice(0, end).replace(/(?<!(?<!\\)(?:\\\\)*\\)[\s;&]+$/, "");
    return { before, added: `; ${ping}`, after: end < line.length ? ` ${line.slice(end)}` : "" };
}

export const pingUrl = (origin: string, key: string, name: string) =>
    `${origin.replace(/\/+$/, "")}/ping/${key}/${name}`;

// Its answer is thrown away: cron mails whatever a job prints.
const CURL = "curl -fsS -m 10 --retry 5 -o /dev/null";
/** The ping a shell sends: how the last command ended, and from where. */
export const curlPing = (url: string) => `${CURL} ${url} -d exit=$? -d machine=$(hostname)`;

/** What a job adds to ping, and where it goes. */
export function snippet(
    kind: SetupKind,
    url: string,
    name: string,
): { where: string; code: string } {
    switch (kind) {
        case "cron":
            return { where: "Add to the end of the crontab line", code: `; ${curlPing(url)}` };
        case "shell":
            return { where: "Near the top of the script", code: `trap '${curlPing(url)}' EXIT` };
        case "systemd":
            return {
                where: `systemctl edit ${name}.service`,
                code: `[Service]\nExecStopPost=/usr/bin/${CURL} ${url} -d exit=\${EXIT_STATUS} -d machine=%H`,
            };
        case "k8s": // no machine: Kubernetes names each run anew
            return {
                where: "First line of the container's script",
                code: `trap '${CURL} ${url} -d exit=$?' EXIT`,
            };
        case "ps":
            return {
                where: "Last line of the script",
                code: `Invoke-RestMethod -Method Post ${url} -Body @{ exit = [int](-not $?); machine = $env:COMPUTERNAME }`,
            };
        case "url":
            return { where: "Call it when the job ends", code: `${url}?exit=0` };
    }
}

/** One harmless line that sends a first ping for every name at once. */
export function testPing(
    kind: SetupKind,
    urlOf: (name: string) => string,
    names: string[],
): { where: string; code: string } {
    // curl expands {a,b} into one request each.
    const url = urlOf(names.length > 1 ? `{${names.join(",")}}` : names[0]);
    switch (kind) {
        case "k8s":
            return {
                where: "Run it once now",
                code: `kubectl create job --from=cronjob/${names[0]} ${names[0]}-test`,
            };
        case "ps":
            return {
                where: "Test it from the server",
                code: `Invoke-RestMethod -Method Post ${url} -Body @{ machine = $env:COMPUTERNAME }`,
            };
        case "url":
            return { where: "Test it in a browser", code: url };
        default:
            return {
                where: "Test it from the server",
                code: `curl -fsS "${url}" -d machine=$(hostname)`,
            };
    }
}
