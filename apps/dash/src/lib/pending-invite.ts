import { readDraft, writeDraft, removeDraft } from "@runwisp/station-ui/utils/draft.js";

const STORAGE_KEY = "runwisp_pending_invite";

export interface PendingInvite {
    token: string;
    // Known once the invite page has looked the token up; login and signup
    // prefill the form from them.
    email?: string;
    orgName?: string;
    name?: string;
}

function isPendingInvite(value: unknown): value is PendingInvite {
    return typeof (value as PendingInvite)?.token === "string";
}

export function setPendingInvite(invite: PendingInvite): void {
    writeDraft(STORAGE_KEY, invite);
}

export function getPendingInvite(): PendingInvite | null {
    const parsed = readDraft(STORAGE_KEY);
    return isPendingInvite(parsed) ? parsed : null;
}

export function clearPendingInvite(): void {
    removeDraft(STORAGE_KEY);
}
