import { test as base, expect, type Page } from "@playwright/test";
import { createTestContext, type TestContext } from "./test-utils";

/**
 * Extended test fixture that provides an authenticated page with a unique organization.
 *
 * The API's signup endpoint starts a session immediately and does not gate
 * the dashboard on email verification, so the fixture can drive the entire
 * onboarding flow through the UI without a side-channel DB poke.
 */
export const test = base.extend<{
    testContext: TestContext;
    authenticatedPage: Page;
}>({
    // Playwright requires the object-destructuring pattern for the fixtures arg;
    // an empty pattern means "no fixture dependencies".
    // eslint-disable-next-line no-empty-pattern
    testContext: async ({}, use) => {
        const ctx = createTestContext();
        await use(ctx);
    },

    authenticatedPage: async ({ page, testContext }, use) => {
        page.on("console", (msg) => console.log(`BROWSER LOG: ${msg.text()}`));

        await page.goto("/signup");
        await page.getByLabel("Name").fill(testContext.name);
        await page.getByLabel("Email").fill(testContext.email);
        await page.getByLabel("Password").fill(testContext.password);
        await page.getByRole("button", { name: /sign up/i }).click();

        // The signup mutation sets the session cookie inline. Wait for the
        // success/onboarding hop, then create an org so the test lands on /
        // with a fully hydrated session + active org.
        await page.waitForURL(/\/(signup\/success|onboarding|verify-email|login|$)/, {
            timeout: 15000,
        });

        if (page.url().includes("login")) {
            await page.getByLabel("Email").fill(testContext.email);
            await page.getByLabel("Password").fill(testContext.password);
            await page.getByRole("button", { name: /sign in/i }).click();
        }

        if (page.url().includes("verify-email") || page.url().includes("signup/success")) {
            // The dashboard does not block on email verification; jump
            // straight to onboarding.
            await page.goto("/onboarding");
        }

        await expect(page.getByText(/create.*organization|workspace/i).first()).toBeVisible({
            timeout: 10000,
        });

        await page.getByLabel(/name/i).first().fill(testContext.orgName);
        await page.getByRole("button", { name: /create/i }).click();

        await page.waitForURL("/");

        await use(page);
    },
});

export { expect };
