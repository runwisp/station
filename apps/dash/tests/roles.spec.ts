import { test, expect } from "./fixtures";

/**
 * The e2e station runs without a license key, so it has only the default
 * roles: creating one is disabled and the create page says why.
 */
test.describe("Roles", () => {
    test("without a license only the default roles exist", async ({ authenticatedPage: page }) => {
        await page.goto("/roles");
        await expect(page.getByRole("heading", { name: "Roles", level: 1 })).toBeVisible();
        for (const name of ["Owner", "Developer", "Operator", "Viewer"]) {
            await expect(page.getByText(name, { exact: true }).first()).toBeVisible();
        }
        await expect(page.getByRole("button", { name: /create role/i })).toBeDisabled();

        await page.goto("/roles/create");
        await expect(page.getByText("Custom roles need a license")).toBeVisible();
    });

    test("opening role detail does not throw uncaught errors", async ({
        authenticatedPage: page,
    }) => {
        const pageErrors: Error[] = [];
        page.on("pageerror", (err) => pageErrors.push(err));

        await page.goto("/roles");
        await page.getByText("Developer", { exact: true }).first().click();
        await page.waitForURL(/\/roles\/[^/]+/);
        await expect(page.getByRole("heading", { name: "Developer" })).toBeVisible({
            timeout: 5000,
        });

        // The role-detail page mounts permissions selector + editor.
        // A regression here usually surfaces as an uncaught error.
        await page.waitForTimeout(500);

        // Leaving hands the page the list's data before it unmounts; a
        // null role there used to land on the error page.
        await page.getByLabel("Breadcrumb").getByRole("link", { name: "Roles" }).click();
        await page.waitForURL("/roles");
        await expect(page.getByText("Developer", { exact: true }).first()).toBeVisible();
        await expect(page.getByRole("heading", { name: "Something went wrong" })).toHaveCount(0);
        expect(
            pageErrors,
            `Unexpected page errors:\n${pageErrors.map((e) => e.message).join("\n")}`,
        ).toEqual([]);
    });
});
