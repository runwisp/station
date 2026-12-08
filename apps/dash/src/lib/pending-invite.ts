import { readDraft, writeDraft, removeDraft } from "@runwisp/station-ui/utils/draft.js";

const STORAGE_KEY = "runwisp_pending_invite";

// An invite left behind (the visitor never signed in) must not steer a later,
// unrelated sign-in, so it only counts for the hour after it was saved.
const MAX_AGE_MS = 60 * 60 * 1000;

export interface PendingInvite {
    token: string;
    // Known once the invite page has looked the token up; login and signup
    // prefill the form from them.
    email?: string;
    orgName?: string;
    name?: string;
}

interface StoredInvite extends PendingInvite {
    savedAt: number;
}

function isStoredInvite(value: unknown): value is StoredInvite {
    const v = value as StoredInvite;
    return typeof v?.token === "string" && typeof v.savedAt === "number";
}

export function setPendingInvite(invite: PendingInvite, now = Date.now()): void {
    writeDraft<StoredInvite>(STORAGE_KEY, { ...invite, savedAt: now });
}

// The saved invite, when it is fresh.
export function freshPendingInvite(now = Date.now()): PendingInvite | null {
    const stored = readDraft(STORAGE_KEY);
    return isStoredInvite(stored) && now - stored.savedAt <= MAX_AGE_MS ? stored : null;
}

// The saved invite for token, when it is fresh. Login and signup pass the
// ?invite= their URL carries, so a leftover entry never steers them on its own.
export function getPendingInvite(
    token: string | null | undefined,
    now = Date.now(),
): PendingInvite | null {
    const invite = freshPendingInvite(now);
    return token && invite?.token === token ? invite : null;
}

export function clearPendingInvite(): void {
    removeDraft(STORAGE_KEY);
}
