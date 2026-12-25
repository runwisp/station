import { getMe, type InstanceInfo } from "#lib/auth/session.js";
import type { LayoutLoad } from "./$types";

export const ssr = false;
export const prerender = false;

export type DashUser = {
    id: string;
    email: string;
    /** The address `email` changes to once the link mailed there is opened. */
    pendingEmail?: string;
    name?: string;
    image?: string;
    /** Set only while the user is an active member of the session's org. */
    activeOrgId?: string;
    activeOrgName?: string;
    permissions: string[];
    /** The station's release version, shown in the sidebar footer. */
    version: string;
    /** What the station is set up to do, and whether this user has a password. */
    instance: InstanceInfo;
};

// `unreachable` separates "the station is down" from "logged out" (getMe
// returns null only on a 401), so an outage doesn't bounce users to login.
export const load: LayoutLoad = async (): Promise<{
    user: DashUser | null;
    unreachable?: boolean;
}> => {
    try {
        const me = await getMe();
        if (!me) return { user: null };

        return {
            user: {
                id: me.user.id,
                email: me.user.email,
                pendingEmail: me.user.pendingEmail,
                name: me.user.name,
                image: me.user.image,
                activeOrgId: me.activeOrg?.id,
                activeOrgName: me.activeOrg?.name,
                permissions: me.permissions ?? [],
                version: me.version,
                instance: me.instance,
            },
        };
    } catch (err) {
        console.error("getMe failed:", err);
        return { user: null, unreachable: true };
    }
};
