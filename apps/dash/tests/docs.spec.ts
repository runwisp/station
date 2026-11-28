import { test, expect } from "./fixtures";

test.describe("Docs", () => {
    test("are readable signed out, deep links included", async ({ page }) => {
        await page.goto("/docs/administration#first-account");
        await expect(page).toHaveURL(/\/docs\/administration#first-account$/);
        await expect(page.getByRole("heading", { name: "First account" })).toBeInViewport();
        await expect(page.getByRole("link", { name: "Sign in" })).toBeVisible();

        await page.getByRole("link", { name: "Tasks", exact: true }).first().click();
        await expect(page.getByRole("heading", { name: "Tasks", level: 1 })).toBeVisible();
    });

    test("open inside the app when signed in", async ({ authenticatedPage: page }) => {
        const nav = page.getByRole("complementary", { name: "Primary" });
        await nav.getByRole("link", { name: "Docs" }).click();
        await page.waitForURL("/docs");
        await expect(
            page.getByRole("heading", { name: "RunWisp Station docs", level: 1 }),
        ).toBeVisible();
        await expect(nav).toBeVisible();
        await expect(page.getByRole("link", { name: "Sign in" })).toHaveCount(0);
    });
});
