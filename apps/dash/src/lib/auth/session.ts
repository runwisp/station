import { apiClient } from "#lib/api/client.js";
import { ApiError, unwrap, unwrapVoid } from "#lib/api/errors.js";
import type { components } from "#lib/api/schema.js";

type UserDTO = components["schemas"]["UserDTO"];
type MeOutputBody = components["schemas"]["MeOutputBody"];
export type InstanceInfo = components["schemas"]["InstanceDTO"];
type OrgStruct = components["schemas"]["OrgStruct"];
export type InviteInfo = components["schemas"]["LookupOutputBody"];

type AuthConfig = components["schemas"]["AuthConfigOutputBody"];

/** Public instance settings for the sign-in pages; undefined when unreachable. */
export async function getAuthConfig(): Promise<AuthConfig | undefined> {
    try {
        return unwrap(await apiClient.GET("/api/v1/auth/config"));
    } catch {
        return undefined;
    }
}

/** False while the account needs a two-factor code too: no session was started. */
export async function login(email: string, password: string, code?: string): Promise<boolean> {
    const out = unwrap(
        await apiClient.POST("/api/v1/auth/login", { body: { email, password, code } }),
    );
    return !out.twoFactorRequired;
}

type SignupResult = {
    user: UserDTO;
    emailVerificationRequired: boolean;
};

export async function signup(
    email: string,
    password: string,
    name: string,
    inviteToken?: string,
    setupToken?: string,
): Promise<SignupResult> {
    const body: components["schemas"]["SignupInputBody"] = { email, password, name };
    if (inviteToken) body.inviteToken = inviteToken;
    if (setupToken) body.setupToken = setupToken;
    const out = unwrap(await apiClient.POST("/api/v1/auth/signup", { body }));
    return { user: out.user, emailVerificationRequired: out.emailVerificationRequired };
}

export async function logout(): Promise<void> {
    unwrapVoid(await apiClient.POST("/api/v1/auth/logout"));
    storeSignedIn(false);
    clearDrafts();
}

// clearDrafts drops the unsaved edit forms this browser kept (task env values
// among them), so the next person to use it can't read them. Only on signing
// out: an expired session keeps them for the same user signing back in.
function clearDrafts(): void {
    try {
        for (const key of Object.keys(localStorage)) {
            if (/^runwisp:[a-z]+-detail-draft:/.test(key)) localStorage.removeItem(key);
        }
    } catch {
        /* storage unavailable: nothing was kept */
    }
}

// Set while this browser holds a session and cleared on sign-out, so the
// layout can tell a session that ended (expired, revoked) from a first visit.
const SIGNED_IN_KEY = "runwisp:signed-in";

export function storeSignedIn(on: boolean): void {
    try {
        if (on) localStorage.setItem(SIGNED_IN_KEY, "1");
        else localStorage.removeItem(SIGNED_IN_KEY);
    } catch {
        /* storage unavailable: the login page just skips the notice */
    }
}

export function hadSession(): boolean {
    try {
        return localStorage.getItem(SIGNED_IN_KEY) === "1";
    } catch {
        return false;
    }
}

export async function forgotPassword(email: string): Promise<void> {
    unwrapVoid(await apiClient.POST("/api/v1/auth/forgot-password", { body: { email } }));
}

export async function resendVerification(email: string): Promise<void> {
    unwrapVoid(await apiClient.POST("/api/v1/auth/resend-verification", { body: { email } }));
}

export async function resetPassword(
    email: string,
    token: string,
    newPassword: string,
): Promise<void> {
    unwrapVoid(
        await apiClient.POST("/api/v1/auth/reset-password", {
            body: { email, token, newPassword },
        }),
    );
}

export async function verifyEmail(email: string, token: string): Promise<void> {
    unwrapVoid(await apiClient.POST("/api/v1/auth/verify-email", { body: { email, token } }));
}

// getMe returns null on 401 (no session) so layout-level code can branch
// cleanly without try/catch. Any other failure throws.
export async function getMe(): Promise<MeOutputBody | null> {
    const res = await apiClient.GET("/api/v1/me");
    if (res.response.status === 401) return null;
    return unwrap(res);
}

export async function setActiveOrg(orgId: string): Promise<MeOutputBody> {
    return unwrap(await apiClient.POST("/api/v1/me/active-org", { body: { orgId } }));
}

export async function acceptInvite(token: string): Promise<{ org: OrgStruct }> {
    return unwrap(await apiClient.POST("/api/v1/invites/accept", { body: { token } }));
}

export async function lookupInvite(token: string): Promise<InviteInfo> {
    return unwrap(await apiClient.POST("/api/v1/invites/lookup", { body: { token } }));
}

export { ApiError };
