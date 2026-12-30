import type { components } from "#lib/api/schema.js";
import { overrideLabel } from "@runwisp/station-ui/components/tasks/overrides.js";
import { diffLines, foldDiff, valueLines, type DiffLine } from "./diff.js";

export type TaskChange = components["schemas"]["TaskChangeDTO"];
export type TaskChangeCopy = components["schemas"]["TaskChangeCopyDTO"];

/** What a change did, in a line. */
export function changeText(c: TaskChange): string {
    if (c.action === "adopt") return "runwisp.toml took over the task";
    const what = [
        ...c.fields.map(overrideLabel),
        ...[...c.secretsSet, ...c.secretsRemoved].map((name) => `secret ${name}`),
    ].join(", ");
    if (c.action === "reset") return `Reset ${what} to runwisp.toml`;
    return `${c.action === "restore" ? "Restored" : "Changed"} ${what}`;
}

/** One field's diff, titled with its label. */
export interface FieldDiff {
    field: string;
    label: string;
    lines: DiffLine[];
}

/** The runners a change (or its restore) reads the same on. */
export interface DiffGroup {
    runnerIds: string[];
    fields: FieldDiff[];
}

export function diffGroups(copies: TaskChangeCopy[], what: "changed" | "restore"): DiffGroup[] {
    const groups = new Map<string, DiffGroup>();
    for (const copy of copies) {
        const fields = copy[what].map((f) => ({
            field: f.field,
            label: overrideLabel(f.field),
            lines: foldDiff(diffLines(valueLines(f.field, f.from), valueLines(f.field, f.to))),
        }));
        const key = JSON.stringify(fields);
        const group = groups.get(key) ?? { runnerIds: [], fields };
        group.runnerIds.push(copy.runnerId);
        groups.set(key, group);
    }
    return [...groups.values()];
}

/** Whether restoring undoes the change and nothing else, on every copy. */
export function restoreMirrors(copies: TaskChangeCopy[]): boolean {
    const key = (fields: TaskChangeCopy["changed"], flip: boolean) =>
        JSON.stringify(
            fields
                .map((f) => (flip ? [f.field, f.to, f.from] : [f.field, f.from, f.to]))
                .map((f) => JSON.stringify(f))
                .sort(),
        );
    return copies.every((c) => key(c.changed, true) === key(c.restore, false));
}

/** What a restore does beyond undoing the change, and what it can't bring back, in words. */
export function restoreNotes(copies: TaskChangeCopy[]): string[] {
    const all = (pick: (c: TaskChangeCopy) => string[]) => [...new Set(copies.flatMap(pick))];
    const secrets = (names: string[]) =>
        `${names.length === 1 ? "Secret" : "Secrets"} ${names.join(", ")}`;
    const missing = all((c) => c.missingSecrets);
    const kept = all((c) => c.keptSecrets);
    const masked = all((c) => c.maskedFields).map(overrideLabel);
    const targets = all((c) => c.missingTargets);
    const later = all((c) =>
        c.restore.map((f) => f.field).filter((f) => !c.changed.some((x) => x.field === f)),
    ).map(overrideLabel);
    return [
        later.length && `Later changes to ${later.join(", ")} are undone too.`,
        missing.length && `${secrets(missing)} can't be restored. Set the value again.`,
        kept.length && `${secrets(kept)} won't change.`,
        masked.length && `${masked.join(", ")} won't change: the old version contains a secret.`,
        targets.length && `Triggers of missing tasks are left out: ${targets.join(", ")}.`,
    ].filter((n): n is string => !!n);
}
