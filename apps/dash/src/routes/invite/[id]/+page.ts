import { errorMessage } from "#lib/api/errors.js";
import { ApiError, lookupInvite, type InviteInfo } from "#lib/auth/session.js";
import type { PageLoad } from "./$types";

// The invitation arrives before the page swaps in. Signed out too: the
// page is how an invited user gets to sign in or sign up.
export const load: PageLoad = async ({ params }) => {
    try {
        return {
            invite: (await lookupInvite(params.id)) as InviteInfo | null,
            invalid: false,
            failed: null,
        };
    } catch (e) {
        // invalid: the token itself is dead; failed: something else went wrong.
        if (e instanceof ApiError && e.status === 400)
            return { invite: null, invalid: true, failed: null };
        return {
            invite: null,
            invalid: false,
            failed: errorMessage(e, "Couldn't load the invitation."),
        };
    }
};
