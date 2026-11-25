import { defineConfig, devices } from "@playwright/test";

export default defineConfig({
    testDir: "./tests",
    fullyParallel: true,
    forbidOnly: !!process.env.CI,
    retries: process.env.CI ? 2 : 0,
    workers: process.env.CI ? 1 : undefined,
    reporter: "list",
    timeout: 30000,
    use: {
        // The station serves the dashboard and API on one port. Point
        // RUNWISP_E2E_DASH_URL at the vite dev server (http://localhost:5173,
        // which proxies /api to the station) to test unbuilt dash changes.
        baseURL: process.env.RUNWISP_E2E_DASH_URL ?? "http://localhost:8787",
        trace: "on-first-retry",
        screenshot: "only-on-failure",
    },
    projects: [
        {
            name: "chromium",
            use: { ...devices["Desktop Chrome"] },
        },
    ],
});
