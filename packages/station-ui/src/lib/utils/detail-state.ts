export function isRecord(value: unknown): value is Record<string, unknown> {
    return value !== null && typeof value === "object" && !Array.isArray(value);
}

// Bump when a form's shape changes: drafts with another version are dropped.
const DRAFT_VERSION = 1;

export interface DraftPayload<TForm> {
    version: number;
    entityId: string;
    updatedAt: number;
    form: TForm;
}

export function createDraftPayload<TForm extends Record<string, unknown>>(
    entityId: string,
    form: TForm,
): DraftPayload<TForm> {
    return { version: DRAFT_VERSION, entityId, updatedAt: Date.now(), form: { ...form } };
}

export function isDraftPayload<TForm>(
    value: unknown,
    entityId: string,
): value is DraftPayload<TForm> {
    if (!isRecord(value)) return false;
    if (value.version !== DRAFT_VERSION || value.entityId !== entityId) return false;
    return isRecord(value.form);
}

export function pickFields<T, K extends keyof T>(source: T, keys: readonly K[]): Pick<T, K> {
    const result = {} as Pick<T, K>;
    for (const key of keys) result[key] = source[key];
    return result;
}

export function snapshotFields<T, K extends keyof T>(form: T, keys: readonly K[]): string {
    return JSON.stringify(pickFields(form, keys));
}
