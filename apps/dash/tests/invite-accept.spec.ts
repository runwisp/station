import { test, expect } from "./fixtures";
import { generateUniqueEmail } from "./test-utils";
import { MAILPIT_URL, waitForEmailLink } from "./helpers/mailbox";

/**
 * Invite a new address, then follow the accept link as that person: create
 * the account from the invite and land in the inviting org. Without SMTP the
 * invite response carries the link; with SMTP it is read from Mailpit, so the
 * spec skips when the station emails invites but no Mailpit is configured.
 */
test.describe("Invites", () => {
    test("an invitee signs up from the link and joins the org", async ({
        authenticatedPage: page,
        testContext,
        browser,
        baseURL,
    }) => {
        const inviteEmail = generateUniqueEmail("invitee");

        const invitePath = await test.step("Invite a new member", async () => {
            await page.goto("/members/invite");
            await page.getByLabel(/email/i).fill(inviteEmail);
            const [res] = await Promise.all([
                page.waitForResponse(
                    (r) => r.url().endsWith("/members/invite") && r.request().method() === "POST",
                ),
                page.getByRole("button", { name: /send invitation/i }).click(),
            ]);
            expect(res.ok(), `invite failed: ${res.status()}`).toBeTruthy();
            const { inviteUrl } = (await res.json()) as { inviteUrl?: string };
            if (!inviteUrl) {
                test.skip(
                    !MAILPIT_URL,
                    "invite was emailed; set RUNWISP_E2E_MAILPIT_URL to read it",
                );
            }
            const link = inviteUrl ?? (await waitForEmailLink(inviteEmail, "/invite/"));
            return new URL(link, baseURL).pathname;
        });

        const invitee = await browser.newContext({ baseURL });
        const guest = await invitee.newPage();

        await test.step("The link describes the invite", async () => {
            await guest.goto(invitePath);
            await expect(
                guest.getByRole("heading", { name: `Join ${testContext.orgName}` }),
            ).toBeVisible();
            await expect(guest.getByText(inviteEmail)).toBeVisible();
            await guest.getByRole("button", { name: "Create account to accept" }).click();
            await guest.waitForURL(/\/signup\?invite=/);
        });

        await test.step("Sign up with the invited address and accept", async () => {
            await expect(guest.getByLabel("Email")).toHaveValue(inviteEmail);
            await guest.getByLabel("Name").fill("Invited User");
            await guest.getByLabel("Password").fill("TestPassword123!");
            await guest.getByRole("button", { name: /sign up/i }).click();
            await guest.waitForURL((u) => u.pathname === "/", { timeout: 15_000 });
        });

        await test.step("The invitee's active org is the inviting one", async () => {
            const me = (await guest.request.get("/api/v1/me").then((r) => r.json())) as {
                activeOrg?: { id: string; name: string };
            };
            expect(me.activeOrg?.name).toBe(testContext.orgName);
        });

        await test.step("The invite is single use", async () => {
            await guest.goto(invitePath);
            await expect(
                guest.getByRole("heading", { name: "This invitation can't be used" }),
            ).toBeVisible();
        });

        await invitee.close();
    });
});
