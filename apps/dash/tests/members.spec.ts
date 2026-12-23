import type { Page } from "@playwright/test";
import { test, expect } from "./fixtures";

// Without SMTP the invite page shows the link to share by hand instead of
// redirecting to /members; with SMTP it redirects straight away.
async function sendInvitation(page: Page) {
    await page.getByRole("button", { name: /send invitation/i }).click();
    const back = page.getByRole("link", { name: /back to members/i });
    await expect(back.or(page.getByRole("button", { name: /invite member/i }))).toBeVisible();
    if (await back.isVisible()) await back.click();
    await page.waitForURL("/members");
}

// The list row, not the "Invitation sent to ..." toast a station with email shows.
const memberEmail = (page: Page, email: string) => page.getByText(email, { exact: true });

test.describe("Member Management", () => {
    test("should invite, edit, and delete a member", async ({ authenticatedPage: page }) => {
        const inviteEmail = `invited-${Date.now()}@example.com`;

        await test.step("Navigate to members page", async () => {
            await page.goto("/members");
            await expect(page.getByRole("heading", { name: "Members" })).toBeVisible();
        });

        await test.step("Invite a new member", async () => {
            await page.getByRole("button", { name: /invite member/i }).click();
            await page.waitForURL("/members/invite");

            // Fill invite form
            await page.getByLabel(/email/i).fill(inviteEmail);

            // Select a role if available
            const roleCards = page.locator('[class*="rounded-lg"][class*="border"]').filter({
                has: page.locator("text=Viewer, Member, Editor, Admin").first(),
            });

            if ((await roleCards.count()) > 0) {
                await roleCards.first().click();
            }

            await sendInvitation(page);
        });

        await test.step("Verify member appears in list", async () => {
            await expect(memberEmail(page, inviteEmail)).toBeVisible({ timeout: 10000 });
        });

        await test.step("Edit the member", async () => {
            await memberEmail(page, inviteEmail).click();
            await page.waitForURL(/\/members\/[^/]+/);

            // Wait for member detail page
            await expect(page.getByRole("heading", { name: inviteEmail })).toBeVisible({
                timeout: 5000,
            });

            // Toggle a role and save.
            await page.getByRole("button", { name: /^developer/i }).click();
            await page.getByRole("button", { name: "Save changes" }).click();
            await expect(page.getByRole("button", { name: "Saved" })).toBeVisible();

            // Return to members list via breadcrumbs
            await page.getByLabel("Breadcrumb").getByRole("link", { name: "Members" }).click();
            await page.waitForURL("/members");
        });

        await test.step("Delete the member", async () => {
            const memberRow = page.locator('tr, [role="row"]').filter({ hasText: inviteEmail });
            const dropdownButton = memberRow.getByRole("button", { name: /^Actions for / });

            await expect(dropdownButton).toBeVisible();
            await expect(dropdownButton).toBeEnabled();

            await dropdownButton.scrollIntoViewIfNeeded();
            await dropdownButton.click();

            await expect(page.getByRole("menuitem", { name: /remove/i })).toBeVisible();
            await page.getByRole("menuitem", { name: /remove/i }).click();

            // Confirm in the modal; the member is still a pending invite.
            await expect(page.getByRole("heading", { name: /cancel invite/i })).toBeVisible();
            await page.getByRole("button", { name: /^cancel invite$/i }).click();
        });

        await test.step("Verify member is removed", async () => {
            await expect(memberEmail(page, inviteEmail)).not.toBeVisible({ timeout: 5000 });
        });
    });

    test("opening member detail does not throw uncaught errors", async ({
        authenticatedPage: page,
    }) => {
        const inviteEmail = `detail-${Date.now()}@example.com`;
        const pageErrors: Error[] = [];
        page.on("pageerror", (err) => pageErrors.push(err));

        await test.step("Invite a member to open later", async () => {
            await page.goto("/members");
            await expect(page.getByRole("heading", { name: "Members" })).toBeVisible();

            await page.getByRole("button", { name: /invite member/i }).click();
            await page.waitForURL("/members/invite");
            await page.getByLabel(/email/i).fill(inviteEmail);
            await sendInvitation(page);
            await expect(memberEmail(page, inviteEmail)).toBeVisible({ timeout: 10000 });
        });

        await test.step("Open member detail page", async () => {
            await memberEmail(page, inviteEmail).click();
            await page.waitForURL(/\/members\/[^/]+/);
            // Give the component a moment to mount and (potentially) throw.
            await page.waitForTimeout(500);

            expect(
                pageErrors,
                `Unexpected page errors after opening member detail:\n${pageErrors.map((e) => e.message).join("\n")}`,
            ).toEqual([]);

            await expect(page.getByRole("heading", { name: inviteEmail })).toBeVisible({
                timeout: 5000,
            });
        });

        await test.step("Assigned roles render", async () => {
            await expect(page.getByText(/assigned roles/i)).toBeVisible({ timeout: 5000 });
        });
    });
});
