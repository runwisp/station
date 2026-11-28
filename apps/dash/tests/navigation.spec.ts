import { test, expect } from "./fixtures";

/**
 * Smoke-test the shell: every sidebar link should land on a page that
 * actually mounts (heading visible) and not bounce us to /onboarding or
 * /login. Catches regressions in route guards, the layout effect that
 * keeps active org valid, and link wiring.
 */
test.describe("Dashboard navigation", () => {
    test("sidebar links navigate to each core page", async ({ authenticatedPage: page }) => {
        const nav = page.getByRole("complementary", { name: "Primary" });

        await test.step("Tasks", async () => {
            await nav.getByRole("link", { name: "Tasks" }).click();
            await page.waitForURL("/tasks");
            await expect(page.getByRole("heading", { name: "Tasks", level: 1 })).toBeVisible();
        });

        await test.step("Runners", async () => {
            await nav.getByRole("link", { name: "Runners" }).click();
            await page.waitForURL("/runners");
            await expect(page.getByRole("heading", { name: "Runners", level: 1 })).toBeVisible();
        });

        await test.step("Members", async () => {
            await nav.getByRole("link", { name: "Members" }).click();
            await page.waitForURL("/members");
            await expect(page.getByRole("heading", { name: "Members" })).toBeVisible();
        });

        await test.step("Roles", async () => {
            await nav.getByRole("link", { name: "Roles" }).click();
            await page.waitForURL("/roles");
            await expect(page.getByRole("heading", { name: "Roles", level: 1 })).toBeVisible();
        });

        await test.step("Overview", async () => {
            await nav.getByRole("link", { name: "Overview" }).click();
            await page.waitForURL("/");
            await expect(page.getByRole("heading", { name: "Overview", level: 1 })).toBeVisible();
        });
    });

    test("active org name is rendered in the sidebar", async ({
        authenticatedPage: page,
        testContext,
    }) => {
        // The OrganizationSelect is hydrated from /api/v1/me; if the
        // active-org effect doesn't settle, the selector renders empty
        // or shows a different org. Either way, this fails fast.
        await expect(page.getByText(testContext.orgName).first()).toBeVisible({ timeout: 5000 });
    });

    test("unauthenticated visit to / redirects to /login", async ({ browser }) => {
        const ctx = await browser.newContext();
        const page = await ctx.newPage();
        try {
            await page.goto("/");
            await page.waitForURL(/\/login$/, { timeout: 10000 });
            await expect(page.getByRole("button", { name: /sign in/i })).toBeVisible();
        } finally {
            await ctx.close();
        }
    });
});
