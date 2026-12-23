import { createHmac } from "node:crypto";
import type { Page } from "@playwright/test";
import { test, expect } from "./fixtures";

// totp is what an authenticator app shows for a base32 secret, `ahead` steps
// of 30 seconds from now.
function totp(secret: string, ahead = 0): string {
    const bits = [...secret]
        .map((c) => "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0"))
        .join("");
    const key = Buffer.from((bits.match(/.{8}/g) ?? []).map((b) => parseInt(b, 2)));
    const counter = Buffer.alloc(8);
    counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000) + ahead));
    const mac = createHmac("sha1", key).update(counter).digest();
    const at = mac[mac.length - 1] & 15;
    return String((mac.readUInt32BE(at) & 0x7fffffff) % 1_000_000).padStart(6, "0");
}

async function submitPassword(page: Page, email: string, password: string) {
    await page.goto("/login?next=/profile");
    await page.getByLabel("Email").fill(email);
    await page.getByLabel("Password").fill(password);
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
}

test("two-factor sign-in: turn on, sign in with codes, turn off", async ({
    authenticatedPage: page,
    testContext: { email, password },
    browser,
    baseURL,
}) => {
    await page.goto("/profile");
    const toggle = page.getByRole("switch", { name: "Two-factor sign-in" });
    await toggle.click();
    const dialog = page.getByRole("dialog");
    // Cancelling leaves the switch off.
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(toggle).not.toBeChecked();
    await toggle.click();
    await dialog.getByLabel("Password").fill(password);
    await dialog.getByRole("button", { name: "Continue" }).click();
    // The secret is spaced out with CSS alone: selecting it gives no spaces.
    await dialog.locator("code").selectText();
    const secret = await page.evaluate(() => String(getSelection()));
    expect(secret).toMatch(/^[A-Z2-7]{32}$/);
    await dialog.getByLabel("Code from your authenticator app").fill(totp(secret));
    await dialog.getByRole("button", { name: "Turn on" }).click();
    await expect(dialog.getByText("Save your recovery codes")).toBeVisible();
    const recovery = (await dialog.locator("code").innerText()).trim().split("\n");
    expect(recovery).toHaveLength(10);
    await dialog.getByRole("button", { name: "Done" }).click();
    await expect(toggle).toBeChecked();
    await expect(page.getByText("10 recovery codes left")).toBeVisible();

    // Another browser: the password alone is no session.
    const other = await (await browser.newContext({ baseURL })).newPage();
    await submitPassword(other, email, password);
    const code = other.getByLabel("Authenticator code");
    await expect(code).toBeFocused();
    expect((await other.request.get("/api/v1/me")).status()).toBe(401);

    // The code that turned it on is spent; the next one isn't.
    await code.fill(totp(secret));
    await other.getByRole("button", { name: "Sign in", exact: true }).click();
    await expect(other.getByText(/wrong or was already used/)).toBeVisible();
    await code.fill(totp(secret, 1));
    await other.getByRole("button", { name: "Sign in", exact: true }).click();
    await other.waitForURL("/profile");

    // A recovery code, in a third one.
    const third = await (await browser.newContext({ baseURL })).newPage();
    await submitPassword(third, email, password);
    await third.getByRole("button", { name: "Use a recovery code" }).click();
    await third.getByLabel("Recovery code").fill(recovery[0]);
    await third.getByRole("button", { name: "Sign in", exact: true }).click();
    await third.waitForURL("/profile");
    await expect(third.getByText("9 recovery codes left")).toBeVisible();

    await toggle.click();
    await dialog.getByLabel("Password").fill(password);
    await dialog.getByRole("button", { name: "Turn off" }).click();
    await expect(toggle).not.toBeChecked();
});
