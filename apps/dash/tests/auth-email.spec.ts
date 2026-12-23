import type { Page } from "@playwright/test";
import { test, expect } from "./fixtures";
import { createTestContext } from "./test-utils";
import { MAILPIT_URL, waitForEmailLink } from "./helpers/mailbox";

/**
 * Email-driven auth flows. They need the station to send SMTP to a Mailpit
 * (see helpers/mailbox.ts) and skip without one. The verification spec also
 * needs RUNWISP_REQUIRE_EMAIL_VERIFICATION on (auto with SMTP set); it skips
 * itself when signup doesn't ask for verification.
 */
test.describe("Email auth flows", () => {
    test.skip(!MAILPIT_URL, "set RUNWISP_E2E_MAILPIT_URL to read the station's email");

    async function login(page: Page, email: string, password: string) {
        await page.goto("/login");
        await page.getByLabel("Email").fill(email);
        await page.getByLabel("Password").fill(password);
        await page.getByRole("button", { name: /^sign in$/i }).click();
    }

    test("signup, verify the email, then sign in", async ({ page }) => {
        const ctx = createTestContext();

        await test.step("Sign up", async () => {
            await page.goto("/signup");
            await page.getByLabel("Name").fill(ctx.name);
            await page.getByLabel("Email").fill(ctx.email);
            await page.getByLabel("Password").fill(ctx.password);
            await page.getByRole("button", { name: /sign up/i }).click();
            await page.waitForURL(/\/(signup\/success|onboarding)?(\?.*)?$/);
            test.skip(
                !page.url().includes("/signup/success"),
                "the station does not require email verification",
            );
            await expect(page.getByText("We've sent a verification link to")).toBeVisible();
            await expect(page.getByText(ctx.email)).toBeVisible();
        });

        await test.step("Signing in before verifying lands back on check-your-inbox", async () => {
            await login(page, ctx.email, ctx.password);
            await page.waitForURL(/\/signup\/success/);
        });

        await test.step("Follow the verification link", async () => {
            const link = new URL(await waitForEmailLink(ctx.email, "/verify-email"));
            await page.goto(link.pathname + link.search);
            await expect(page.getByText("Email verified", { exact: true })).toBeVisible();
        });

        await test.step("Sign in now works", async () => {
            await login(page, ctx.email, ctx.password);
            // No org yet: the dashboard sends a fresh account to onboarding.
            await page.waitForURL(/\/onboarding/);
            const me = await page.request.get("/api/v1/me");
            expect(me.ok()).toBeTruthy();
        });
    });

    test("reset a forgotten password via the emailed link", async ({
        authenticatedPage: page,
        testContext,
        browser,
        baseURL,
    }) => {
        const newPassword = "NewPassword456!";
        const guestContext = await browser.newContext({ baseURL });
        const guest = await guestContext.newPage();

        await test.step("Request a reset link", async () => {
            await guest.goto("/forgot-password");
            await guest.getByLabel(/email/i).fill(testContext.email);
            await guest.getByRole("button", { name: /send reset link/i }).click();
            await expect(guest.getByText(/check your email/i)).toBeVisible();
        });

        await test.step("Set a new password from the email", async () => {
            const link = new URL(await waitForEmailLink(testContext.email, "/reset-password"));
            await guest.goto(link.pathname + link.search);
            await guest.getByLabel("New password").fill(newPassword);
            await guest.getByLabel("Confirm password").fill(newPassword);
            await guest.getByRole("button", { name: "Reset password" }).click();
            await expect(guest.getByText("Password reset. Taking you to sign in…")).toBeVisible();
            await guest.waitForURL(/\/login$/);
        });

        await test.step("Only the new password signs in", async () => {
            await login(guest, testContext.email, testContext.password);
            await expect(guest.getByText(/sign-in failed/i)).toBeVisible();

            await login(guest, testContext.email, newPassword);
            await guest.waitForURL((u) => u.pathname === "/");
        });

        await guestContext.close();
        // The reset revokes existing sessions, including the fixture's.
        expect((await page.request.get("/api/v1/me")).status()).toBe(401);
    });
});
