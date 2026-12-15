import { randomUUID } from "crypto";
import { request as playwrightRequest } from "@playwright/test";
import { test, expect } from "./fixtures";

test.describe("API tokens", () => {
    test("create a token, use it as a bearer, then revoke it", async ({
        authenticatedPage: page,
        baseURL,
    }) => {
        const name = `ci-${randomUUID().slice(0, 8)}`;
        const me = (await page.request.get("/api/v1/me").then((r) => r.json())) as {
            activeOrgId: string;
        };
        // A cookie-less client, so only the bearer token authenticates.
        const bare = await playwrightRequest.newContext({ baseURL });
        const asToken = (token: string) =>
            bare
                .get(`/api/v1/orgs/${me.activeOrgId}/tasks`, {
                    headers: { Authorization: `Bearer ${token}` },
                })
                .then((r) => r.status());

        await page.goto("/settings/api-tokens");
        await expect(page.getByRole("heading", { name: "API tokens", level: 1 })).toBeVisible();

        const token = await test.step("Create a token", async () => {
            await page.getByRole("button", { name: "Create token" }).click();
            const dialog = page.getByRole("dialog", { name: "Create API token" });
            await dialog.getByLabel("Name").fill(name);
            await dialog.getByRole("button", { name: "Create token" }).click();

            const result = page.getByRole("dialog", { name: "Token created" });
            const value = await result.locator("input[readonly]").inputValue();
            expect(value).toMatch(/^rwapi_/);
            await result.getByRole("button", { name: "Done" }).click();
            return value;
        });

        const row = page.locator('tr, [role="row"]').filter({ hasText: name });
        await expect(row).toBeVisible();

        await test.step("The token authenticates API calls", async () => {
            expect(await asToken(token)).toBe(200);
        });

        await test.step("Revoke it", async () => {
            await row.getByRole("button", { name: /^Actions for / }).click();
            await page.getByRole("menuitem", { name: "Revoke token" }).click();
            await page
                .getByRole("dialog")
                .filter({ hasText: `Revoke ${name}?` })
                .getByRole("button", { name: "Revoke token" })
                .click();
            await expect(row).toHaveCount(0);
            expect(await asToken(token)).toBe(401);
        });

        await bare.dispose();
    });
});
