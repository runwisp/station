import { randomUUID } from "crypto";
import { existsSync, readFileSync } from "node:fs";
import { test, expect } from "./fixtures";
import { RUNNER_BINARY, startRunner, type RunnerHandle } from "./helpers/runner-process";

interface TaskRow {
    id: string;
    runnerId: string;
    name: string;
    source: "toml" | "station";
    deletedAt?: string;
}

interface RunRow {
    id: string;
    status: string;
}

/**
 * Drive the real `runwisp daemon` binary against the Station:
 *   1. mint a runner + token via REST,
 *   2. boot the daemon with the demo TOML,
 *   3. assert its TOML tasks appear (the daemon's tasks:sync over the
 *      WebSocket) on the dashboard,
 *   4. trigger an `api_trigger = true` task and assert the run row
 *      reaches a terminal status in the Station.
 *
 * Requires the `runwisp` binary: build it from the daemon repo
 * (https://github.com/runwisp/runwisp) and set RUNWISP_BINARY=/abs/path.
 * Skipped when the binary is missing.
 * Override the demo TOML location with RUNWISP_DEMO_TOML=/abs/path.
 *
 * The runner dials the same origin the browser uses (Playwright's baseURL:
 * the station, or the vite dev proxy in front of it) as its Station URL.
 */
test.describe("Real runner e2e", () => {
    // Fixture setup (signup → onboard → create org) plus spawning the real
    // runner + waiting for dispatch easily blows the 5s default. Configure at
    // the describe scope so the budget covers fixture setup too; calling
    // test.setTimeout inside the test body fires after fixtures already ran.
    test.describe.configure({ timeout: 120_000 });
    test.skip(!existsSync(RUNNER_BINARY), `no runwisp binary at ${RUNNER_BINARY}`);

    test("demo runwisp.toml syncs and one API-triggered run completes", async ({
        authenticatedPage: page,
        baseURL,
    }, testInfo) => {
        // The Station caps runner id at 32 chars; "e2e-" + 6 hex digits = 10 chars.
        const runnerId = `e2e-${randomUUID().slice(0, 6)}`;
        let runner: RunnerHandle | undefined;

        // Make sure the subprocess is torn down whether the test passes or
        // fails. Playwright `test.afterEach` doesn't have closure scope here,
        // so wire it through a try/finally below.
        const cleanup = async () => {
            if (runner) {
                await runner.stop();
                try {
                    const logBytes = readFileSync(runner.logPath);
                    await testInfo.attach("runwisp.log", {
                        body: logBytes,
                        contentType: "text/plain",
                    });
                } catch {
                    // Log may be absent if the binary failed to launch.
                }
            }
        };
        try {
            const me = (await page.request.get("/api/v1/me").then((r) => r.json())) as {
                activeOrgId: string;
            };
            const orgId = me.activeOrgId;

            await test.step("Seed a runner via REST", async () => {
                const res = await page.request.post(`/api/v1/orgs/${orgId}/runners`, {
                    data: { id: runnerId },
                });
                expect(res.ok(), `runner seed failed: ${res.status()}`).toBeTruthy();
            });

            const token = await test.step("Mint a runner token", async () => {
                const res = await page.request.post(
                    `/api/v1/orgs/${orgId}/runners/${runnerId}/tokens`,
                    { data: {} },
                );
                expect(res.ok(), `mint token failed: ${res.status()}`).toBeTruthy();
                const body = (await res.json()) as { token: string };
                expect(body.token).toMatch(/^rwrun_/);
                return body.token;
            });

            await test.step("Spawn the real runwisp binary", async () => {
                runner = startRunner({
                    stationURL: baseURL!,
                    stationToken: token,
                });
            });

            const demoTaskNames = ["backup-postgres", "healthcheck-api", "deploy-migrate"];

            const matchedTasks =
                await test.step("Demo TOML tasks sync into the Station DB", async () => {
                    return await waitFor(
                        async () => {
                            const res = await page.request.get(`/api/v1/orgs/${orgId}/tasks`);
                            if (!res.ok()) return undefined;
                            const body = (await res.json()) as { tasks: TaskRow[] };
                            const mine = body.tasks.filter((t) => t.runnerId === runnerId);
                            const present = demoTaskNames.every((name) =>
                                mine.some((t) => t.name === name && t.source === "toml"),
                            );
                            return present ? mine : undefined;
                        },
                        15_000,
                        500,
                        "demo TOML tasks did not appear in /tasks within 15s",
                    );
                });

