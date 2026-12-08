import { expect, test } from "bun:test";
import { freshPendingInvite, getPendingInvite, setPendingInvite } from "./pending-invite.js";

test("a saved invite counts only for its own token and for an hour", () => {
    const store = new Map<string, string>();
    (globalThis as { window?: unknown }).window = {
        localStorage: {
            getItem: (k: string) => store.get(k) ?? null,
            setItem: (k: string, v: string) => store.set(k, v),
            removeItem: (k: string) => store.delete(k),
        },
    };
    const t0 = 1_000_000;
    setPendingInvite({ token: "abc", email: "a@example.com" }, t0);

    expect(getPendingInvite("abc", t0 + 1000)?.email).toBe("a@example.com");
    // A sign-in without ?invite= never picks it up.
    expect(getPendingInvite(null, t0)).toBeNull();
    expect(getPendingInvite("other", t0)).toBeNull();
    // Stale after an hour.
    expect(getPendingInvite("abc", t0 + 61 * 60 * 1000)).toBeNull();
    expect(freshPendingInvite(t0 + 61 * 60 * 1000)).toBeNull();
    // Entries saved before savedAt existed are stale too.
    store.set("runwisp_pending_invite", JSON.stringify({ token: "abc" }));
    expect(getPendingInvite("abc", t0)).toBeNull();
});
