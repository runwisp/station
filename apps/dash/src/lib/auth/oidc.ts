/** Where the browser goes to sign in with the station's single sign-on provider. */
export function oidcStartUrl(opts: {
    next?: string | null;
    invite?: string | null;
    setup?: string | null;
}): string {
    const params = new URLSearchParams();
    // Same-origin paths only; the station also refuses anything else.
    if (opts.next && /^\/(?![/\\])/.test(opts.next)) params.set("next", opts.next);
    if (opts.invite) params.set("invite", opts.invite);
    if (opts.setup) params.set("setup", opts.setup);
    const query = params.toString();
    return `/api/v1/auth/oidc/start${query ? `?${query}` : ""}`;
}

/** The message for the ?oidc_error= code the station redirects back with. */
export function oidcErrorMessage(code: string | null, name: string): string | undefined {
    switch (code) {
        case null:
        case "":
            return undefined;
        case "email_unverified":
            return `${name} did not confirm a verified email address for your account.`;
        case "domain":
            return "Your email domain is not allowed to sign in to this station.";
        case "unavailable":
            return `${name} can't be reached right now. Please try again later.`;
        case "setup":
            return "This station has no account yet. Open the setup link from the station's log to create the first one.";
        case "signup":
            return "There is no account for this email, and this station only lets new users join with an invite.";
        case "conflict":
            return `This email belongs to an account linked to a different ${name} identity.`;
        case "operator":
            return `This email belongs to the station's operator. Sign in with your password, then link ${name} from your profile.`;
        case "license":
            return `Sign-in with ${name} needs a license key on this station. Until its operator adds one, only they can sign in, with a password.`;
        case "denied":
            return `Sign-in with ${name} was cancelled.`;
        default:
            return `Sign-in with ${name} failed. Please try again.`;
    }
}

/** Why a sensitive change asks a single sign-on account for a fresh sign-in instead of a password. */
export const SSO_RECENT_SIGNIN =
    "Needs a sign-in within the last 10 minutes. If it has been longer, sign out and sign in again.";
