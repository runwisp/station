import { test, expect } from "./fixtures";
import { MAILPIT_URL } from "./helpers/mailbox";

/**
 * Auth surface coverage that doesn't require a logged-in fixture:
 *   - Cross-links between /login, /signup, /forgot-password
 *   - Forgot-password success state lands on the email-sent message
 * Plus a logged-in flow for sign-out from the user menu.
 */
test.describe("Auth flows", () => {
    test("login ↔ signup links navigate correctly", async ({ page }) => {
        await page.goto("/login");
        await expect(page.getByRole("heading", { name: "RunWisp" })).toBeVisible();

        await page.getByRole("button", { name: /^sign up$/i }).click();
        await page.waitForURL(/\/signup$/);
        await expect(page.getByRole("button", { name: /^sign up$/i })).toBeVisible();

        await page.getByRole("button", { name: /^sign in$/i }).click();
        await page.waitForURL(/\/login$/);
        await expect(page.getByRole("button", { name: /^sign in$/i })).toBeVisible();
    });

    test("forgot-password renders success state on submit", async ({ page }) => {
        await page.goto("/login");
        await page.getByRole("button", { name: /forgot password\?/i }).click();
        await page.waitForURL(/\/forgot-password$/);
        // Without email the page shows the server-side reset command instead.
        if (!MAILPIT_URL) {
            await expect(page.getByText(/station reset-password/)).toBeVisible();
            return;
        }

        await page.getByLabel(/email/i).fill(`reset-${Date.now()}@example.com`);
        await page.getByRole("button", { name: /send reset link/i }).click();

        // The API intentionally returns success regardless of whether
        // the email exists (to avoid account enumeration). The dashboard
        // mirrors that by always flipping into the success state.
        await expect(page.getByText(/check your email/i)).toBeVisible({ timeout: 10000 });
    });

    test("login form rejects bad credentials with an inline error", async ({ page }) => {
        await page.goto("/login");
        await page.getByLabel(/email/i).fill("nope@example.com");
        await page.getByLabel(/password/i).fill("wrong-password");
        await page.getByRole("button", { name: /^sign in$/i }).click();

        await expect(page.getByText(/sign-in failed/i)).toBeVisible({ timeout: 10000 });
        await expect(page).toHaveURL(/\/login$/);
    });

    test("sign-out from the user menu clears the session", async ({ authenticatedPage: page }) => {
        // The user menu lives inside the <header role="banner">. Both the
        // menu trigger and per-row action dropdowns share aria-label="Options",
        // so we scope to the banner to disambiguate.
        const banner = page.getByRole("banner");
        await banner.getByRole("button", { name: "Options" }).click();

        await page.getByRole("button", { name: /sign out/i }).click();

        // `handleSignOut` flips window.location to "/", which the layout
        // turns into a /login redirect once the session cookie is gone.
        await page.waitForURL(/\/login$/, { timeout: 10000 });

        const me = await page.request.get("/api/v1/me");
        expect(me.status(), "expected /me to be unauthorized after logout").toBeGreaterThanOrEqual(
            400,
        );
    });
});
