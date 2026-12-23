import { randomUUID } from "crypto";
import { expect, type Page } from "@playwright/test";

/**
 * Generate a unique organization name to avoid collisions in parallel tests
 */
function generateUniqueOrgName(prefix = "TestOrg"): string {
    const uuid = randomUUID().slice(0, 8);
    const timestamp = Date.now().toString(36);
    return `${prefix}-${uuid}-${timestamp}`;
}

/**
 * Generate a unique test email
 */
export function generateUniqueEmail(prefix = "test"): string {
    const uuid = randomUUID().slice(0, 8);
    return `${prefix}-${uuid}@example.com`;
}

/**
 * Test context holding credentials and org info for a single test
 */
export interface TestContext {
    email: string;
    password: string;
    name: string;
    orgName: string;
}

/**
 * Create a new test context with unique credentials
 */
export function createTestContext(orgPrefix = "TestOrg"): TestContext {
    return {
        email: generateUniqueEmail(),
        password: "TestPassword123!",
        name: "Test User",
        orgName: generateUniqueOrgName(orgPrefix),
    };
}

/** The signed-in user's organization. */
export async function activeOrgId(page: Page): Promise<string> {
    const me = (await (await page.request.get("/api/v1/me")).json()) as { activeOrgId: string };
    return me.activeOrgId;
}

/** Creates a runner over the API; returns its organization. */
export async function seedRunner(page: Page, id: string): Promise<string> {
    const orgId = await activeOrgId(page);
    const res = await page.request.post(`/api/v1/orgs/${orgId}/runners`, { data: { id } });
    expect(res.ok(), `runner seed failed: ${res.status()}`).toBeTruthy();
    return orgId;
}
