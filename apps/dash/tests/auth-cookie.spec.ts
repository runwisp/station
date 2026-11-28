import { test, expect } from "./fixtures";

/**
 * Lock in two assumptions that would otherwise only blow up in manual QA:
 *  1. The session cookie is named `runwisp_session`.
 *  2. After authentication, GET /api/v1/me returns the user + the active org
 *     created by the fixture, so the dashboard's hydration path is intact.
 */
test("session uses runwisp_session cookie and /me returns the active org", async ({
    authenticatedPage: page,
    testContext,
}) => {
    const cookies = await page.context().cookies();
    const session = cookies.find((c) => c.name === "runwisp_session");
    expect(session, "expected runwisp_session cookie to be set after signup").toBeDefined();

    const me = await page.request
        .get("/api/v1/me")
        .then((r) => (r.ok() ? r.json() : Promise.reject(new Error(`/me ${r.status()}`))));

    expect(me.user.email).toBe(testContext.email);
    expect(me.activeOrgId).toBeTruthy();
    expect(me.activeOrg?.name).toBe(testContext.orgName);
});
