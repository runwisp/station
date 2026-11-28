import { randomUUID } from "crypto";

/**
 * Generate a unique organization name to avoid collisions in parallel tests
 */
export function generateUniqueOrgName(prefix = "TestOrg"): string {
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
