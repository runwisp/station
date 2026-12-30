import { pickTaskEditFields } from "./task-detail-state.js";
import {
    applyForm,
    FIELD_KEYS,
    groupsOf,
    pendingOf,
    prune,
    setValue,
    settle,
    TAB_KEYS,
    valueOf,
    type Edits,
    type FieldKey,
    type FieldValues,
    type PendingLine,
    type Saved,
} from "./runner-edits.js";
import type { SecretRef, Task, TaskSchedule } from "./types.js";

/**
 * Each runner's saved task form and unsaved edits, for a task on several
 * runners (see runner-edits.ts). Construct it during component init.
 */
export class RunnerDrafts {
    saved = $state<Saved>({});
    edits = $state<Edits>({});
    /** Each runner's saved secrets, by runner id; not a form field. */
    secrets = $state<Record<string, SecretRef[]>>({});
    /** The runners with unsaved edits, by id. */
    edited: string[] = $derived(Object.keys(this.edits).sort());
    /** One line per field and new value, with the runners it goes to. */
    pending: PendingLine[] = $derived(pendingOf(this.edits));

    /** Takes a runner's saved task; edits it made equal to it go. */
    load(runnerId: string, task: Task, schedules: TaskSchedule[]) {
        this.saved[runnerId] = { ...pickTaskEditFields(task), schedules };
        this.secrets[runnerId] = task.secrets ?? [];
        prune(this.saved, this.edits);
    }

    /** Forgets every runner: the page moved to another task. */
    reset() {
        this.saved = {};
        this.edits = {};
        this.secrets = {};
    }

    has(runnerId: string) {
        return runnerId in this.saved;
    }

    value(runnerId: string, key: FieldKey) {
        return valueOf(this.saved, this.edits, runnerId, key);
    }

    /** The runner's form with its unsaved edits, as plain values. */
    form(runnerId: string): FieldValues {
        return $state.snapshot({ ...this.saved[runnerId], ...this.edits[runnerId] }) as FieldValues;
    }

    /** The form on screen shows from; its changed fields go to runners. */
    apply(runners: readonly string[], from: string, form: FieldValues) {
        applyForm(this.saved, this.edits, runners, from, form);
    }

    /** Gives runners from's value of each key. */
    copy(keys: readonly FieldKey[], runners: readonly string[], from: string) {
        for (const k of keys)
            setValue(this.saved, this.edits, k, runners, $state.snapshot(this.value(from, k)));
    }

    groups(keys: readonly FieldKey[], runners: readonly string[]) {
        return groupsOf(this.saved, this.edits, keys, runners);
    }

    /** Whether any runner has an unsaved edit on the editor tab. */
    tabEdited(tab: keyof typeof TAB_KEYS) {
        return Object.values(this.edits).some((e) => TAB_KEYS[tab].some((k) => k in e));
    }

    /** Drops every runner's edits. */
    discard() {
        this.edits = {};
    }

    /** Drops the edits in sent, now saved; what the user changed since stays. */
    settle(sent: Edits) {
        settle(this.edits, sent);
    }

    /** Puts the runners' fields back to their saved values. */
    discardFields(runners: readonly string[], keys: readonly string[]) {
        for (const id of runners)
            for (const k of FIELD_KEYS)
                if (keys.includes(k))
                    setValue(this.saved, this.edits, k, [id], $state.snapshot(this.saved[id]?.[k]));
    }
}
