import { randomUUID } from "crypto";
import { test, expect } from "./fixtures";

test.describe("Notifications", () => {
    test("create an in-app channel, then delete it", async ({ authenticatedPage: page }) => {
        const channel = `inbox-${randomUUID().slice(0, 8)}`;

        await test.step("Open the Channels tab", async () => {
            await page.goto("/settings/notifications");
            await expect(
                page.getByRole("heading", { name: "Notifications", level: 1 }),
            ).toBeVisible();
            await page.getByRole("tab", { name: "Channels" }).click();
            // A new org starts with an in-app inbox channel.
            await expect(page.getByText("New channel")).toBeVisible();
        });

        await test.step("Add an in-app channel", async () => {
            await page.getByRole("button", { name: "New channel" }).click();
            const dialog = page.getByRole("dialog", { name: "New channel" });
            // New channels default to an external type; In-app needs no credentials.
            await dialog.locator('button[aria-haspopup="listbox"]').first().click();
            await page.getByRole("button", { name: /^In-app inbox/ }).click();
            await dialog.getByPlaceholder("e.g. Ops Slack").fill(channel);
            await dialog.getByRole("button", { name: "Create channel" }).click();
            await expect(dialog).toBeHidden();
        });

        const row = page.locator('tr, [role="row"]').filter({ hasText: channel });
        await test.step("Channel is listed as enabled", async () => {
            await expect(row).toBeVisible();
            await expect(row.getByText("In-app inbox")).toBeVisible();
            await expect(row.getByText("Disabled")).toHaveCount(0);
        });

        await test.step("Delete it", async () => {
            await row.getByRole("button", { name: /^Actions for / }).click();
            await page.getByRole("menuitem", { name: "Delete" }).click();
            await page
                .getByRole("dialog")
                .filter({ hasText: `Delete ${channel}?` })
                .getByRole("button", { name: "Delete channel", exact: true })
                .click();
            await expect(row).toHaveCount(0);
        });
    });
});
