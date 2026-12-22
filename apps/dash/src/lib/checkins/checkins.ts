import { formatDayMonth, formatTimeHM } from "@runwisp/ui/utils/format.js";
import { plural } from "@runwisp/station-common";
import type { components } from "#lib/api/schema.js";

type Schemas = components["schemas"];
export type CheckIn = Schemas["CheckInDTO"];
export type CheckInDetail = Schemas["DetailDTO"];
export type CheckInList = Schemas["ListOutputBody1"];
export type CheckInState = CheckIn["state"];
export type Machine = Schemas["MachineDTO"];
export type Ping = Schemas["PingDTO"];
export type PingKey = Schemas["PingKeyOutputBody"];

type Tone = "success" | "warning" | "danger" | "muted";

// One word and colour per state, shared by every check-in view. The label
// always rides with the dot, so colour is never the only signal. The order,
// worst first, is the station's.
export const STATES: Record<CheckInState, { label: string; tone: Tone }> = {
    failed: { label: "Failed", tone: "danger" },
    missed: { label: "Missed", tone: "danger" },
    late: { label: "Late", tone: "warning" },
    no_schedule: { label: "No schedule", tone: "muted" },
    waiting: { label: "No pings yet", tone: "muted" },
    connected: { label: "Connected", tone: "muted" },
    ok: { label: "On time", tone: "success" },
    disabled: { label: "Disabled", tone: "muted" },
};

export const TONE_TEXT: Record<Tone, string> = {
    success: "text-success-soft-text",
    warning: "text-warning-soft-text",
    danger: "text-danger-soft-text",
    muted: "text-on-surface-muted",
};

export const isBad = (s: CheckInState) => s === "failed" || s === "missed";

/** "Failed", or for several machines "1 failed, 2 missed". */
export function statusLabel(c: CheckIn): string {
    if (c.machines < 2 || !isBad(c.state)) return STATES[c.state].label;
    // Neither when every machine stopped pinging: those have their own alert.
    return (
        [c.failed && `${c.failed} failed`, c.missed && `${c.missed} missed`]
            .filter(Boolean)
            .join(", ") || STATES[c.state].label
    );
}

/** "web-1, web-2, web-3 +4" of `total` names, given the first ones. */
export function someNames(names: string[], total = names.length): string {
    const more = total - names.length;
    return names.join(", ") + (more > 0 ? ` +${more}` : "");
}

/** The machines the status is about: failed and missed ones, else late ones. */
export function troubleNames(c: CheckIn): string {
    const n = c.failed + c.missed || c.late;
    return someNames(c.trouble.slice(0, n), n);
}

/** "2 h 10 min", "45 min": how late something came. */
export function lasted(seconds: number): string {
    const min = Math.max(1, Math.round(seconds / 60));
    const h = Math.floor(min / 60);
    return [h && `${h} h`, min % 60 && `${min % 60} min`].filter(Boolean).join(" ");
}

/** "today 03:00", "tomorrow 03:00", "23 Dec, 03:00", in the browser's zone. */
export function dayTime(at: string | Date, now: Date): string {
    const d = new Date(at);
    const midnight = (t: Date) => new Date(t).setHours(0, 0, 0, 0);
    const days = Math.round((midnight(d) - midnight(now)) / 86_400_000);
    const day = { "-1": "yesterday", "0": "today", "1": "tomorrow" }[String(days)];
    return day ? `${day} ${formatTimeHM(d)}` : `${formatDayMonth(d)}, ${formatTimeHM(d)}`;
}

export const checkInHref = (name: string, machine = "") =>
    `/check-ins/${encodeURIComponent(name)}${machine ? `?machine=${encodeURIComponent(machine)}` : ""}`;
export const machineHref = (machine: string) => `/check-ins?machine=${encodeURIComponent(machine)}`;

export type CheckInAlert = { href: string; title: string; detail: string; at: string };

function checkInAlert(c: CheckIn): CheckInAlert {
    const names = troubleNames(c);
    return {
        href: checkInHref(c.name),
        title: `${c.name} ${c.state === "failed" ? "failed" : "didn't ping"}`,
        detail: [c.failed > 0 && c.missed > 0 && statusLabel(c), names && `on ${names}`]
            .filter(Boolean)
            .join(" "),
        at: c.since ?? c.lastPingAt ?? "",
    };
}

// One line however many: machines that stop together usually share a cause.
function downAlert(down: CheckInList["downMachines"], total: number): CheckInAlert[] {
    if (total === 0) return [];
    const [d] = down;
    if (total === 1)
        return [
            {
                href: machineHref(d.machine),
                title: `${d.machine} stopped pinging`,
                detail: `${plural(d.missed, "check-in")} missed`,
                at: d.lastPingAt,
            },
        ];
    const names = down.slice(0, 3).map((m) => m.machine);
    return [
        {
            href: "/check-ins",
            title: `${total} machines stopped pinging`,
            detail: someNames(names, total),
            at: "",
        },
    ];
}

/**
 * Overview's lines for check-ins: the machines that stopped pinging, then each
 * check-in that failed or missed apart from them. Past `limit` the rest
 * fold into one line, so a bad night can't push everything else off the page.
 */
export function checkInAlerts(
    list: Pick<CheckInList, "checkIns" | "downMachines" | "downMachineCount" | "nextCursor">,
    limit = 5,
): CheckInAlert[] {
    const out = downAlert(list.downMachines, list.downMachineCount);
    // Worst first: past the first one that's fine, the rest are too.
    const fine = list.checkIns.findIndex((c) => !isBad(c.state));
    const bad = list.checkIns.slice(0, fine < 0 ? undefined : fine);
    out.push(...bad.filter((c) => c.failed + c.missed > 0).map(checkInAlert));
    if (out.length <= limit) return out;
    // A full page of trouble may go on past it.
    const more = list.nextCursor && fine < 0 ? "+" : "";
    return [
        ...out.slice(0, limit - 1),
        {
            href: "/check-ins",
            title: `${out.length - limit + 1}${more} more check-ins`,
            detail: "",
            at: "",
        },
    ];
}
