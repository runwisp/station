import type { AuditEvent } from "./audit.js";

// The fields a task.update changed (details.fields, REST names), [] for any
// other event or an older one recorded without them.
export function changedFields(e: AuditEvent): string[] {
    const f = e.details?.fields;
    return Array.isArray(f) ? f.filter((k): k is string => typeof k === "string") : [];
}

// One row of a change list: an event, or one save across several runners
// (its events on each copy).
export interface ChangeGroup {
    event: AuditEvent;
    targetIds: string[];
}

// Events one save made on several targets (same actor, action and fields,
// on different targets, within windowMs of the newest) fold into one group.
// events are newest first, as the audit log lists them.
export function groupChanges(events: AuditEvent[], windowMs = 5000): ChangeGroup[] {
    const key = (e: AuditEvent) =>
        JSON.stringify([e.actorKind, e.actorUserId, e.action, changedFields(e)]);
    const out: ChangeGroup[] = [];
    for (const e of events) {
        const g = out.at(-1);
        if (
            g &&
            e.targetId &&
            key(g.event) === key(e) &&
            !g.targetIds.includes(e.targetId) &&
            Date.parse(g.event.at) - Date.parse(e.at) <= windowMs
        ) {
            g.targetIds.push(e.targetId);
            continue;
        }
        out.push({ event: e, targetIds: e.targetId ? [e.targetId] : [] });
    }
    return out;
}
