import { randomUUID } from "crypto";
import { test, expect } from "./fixtures";

/**
 * Cover the runner-connect wizard end-to-end:
 *   1. /runners empty list shows the Connect runner CTA
 *   2. The 3-step wizard (type → config → token) returns a real install command
 *   3. "Done" opens the new runner, and it is visible in the list
 *   4. The list-row dropdown can delete it
 */
test.describe("Runners", () => {
    test("connect a host runner via the wizard, then delete it from the list", async ({
        authenticatedPage: page,
    }) => {
        const runnerId = `host-${randomUUID().slice(0, 8)}`;

        await test.step("Open the runners page from the sidebar", async () => {
            await page
                .getByRole("complementary", { name: "Primary" })
                .getByRole("link", { name: "Runners" })
                .click();
            await page.waitForURL("/runners");
            await expect(page.getByRole("heading", { name: "Runners", level: 1 })).toBeVisible();
        });

        await test.step("Start the connect-runner wizard", async () => {
            // The header CTA and the empty-state CTA both open the wizard.
            await page
                .getByRole("button", { name: /connect runner/i })
                .first()
                .click();
            await page.waitForURL("/runners/connect");
            await expect(page.getByRole("heading", { name: /name your runner/i })).toBeVisible();
        });

        await test.step("Step 1: fill ID and submit", async () => {
            await page.getByLabel(/runner id/i).fill(runnerId);
            await page.getByRole("button", { name: /create runner/i }).click();

            // Step 2 confirmation: token + Docker command must render before
            // we declare the API contract intact.
            await expect(page.getByRole("heading", { name: /runner created/i })).toBeVisible({
                timeout: 10000,
            });
            await expect(page.getByText(/RUNWISP_STATION_TOKEN=/)).toBeVisible();
            await expect(page.getByText(/runwisp\/runwisp:latest-docker station/)).toBeVisible();
        });

        await test.step("Step 3: finish opens the runner, list shows it", async () => {
            await page.getByRole("button", { name: /^done$/i }).click();
            await page.waitForURL(`/runners/${runnerId}`, { timeout: 10000 });
            await page.goto("/runners");
            await expect(page.getByText(runnerId)).toBeVisible({ timeout: 10000 });
        });

        await test.step("Delete the runner from the list", async () => {
            const row = page.locator('tr, [role="row"]').filter({ hasText: runnerId });
            const dropdown = row.getByRole("button", { name: /^Actions for / });
            await dropdown.scrollIntoViewIfNeeded();
            await dropdown.click();

            await page.getByRole("menuitem", { name: /delete/i }).click();

            // A single delete names the runner.
            await expect(
                page.getByRole("heading", { name: `Delete runner ${runnerId}?` }),
            ).toBeVisible();
            await page.getByRole("button", { name: /^delete$/i }).click();

            // Check the row, not getByText: the "Runner X deleted." toast also
            // names the runner, and two matches is a strict-mode failure.
            await expect(row).toHaveCount(0, { timeout: 10000 });
        });
    });

    test("cancelling step 1 returns to the runners list", async ({ authenticatedPage: page }) => {
        await page.goto("/runners/connect");
        await page.getByRole("button", { name: /^cancel$/i }).click();
        await page.waitForURL("/runners");
        await expect(page.getByRole("heading", { name: "Runners", level: 1 })).toBeVisible();
    });
});
