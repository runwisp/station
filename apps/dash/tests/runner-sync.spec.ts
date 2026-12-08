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

            const demoTaskNames = [
                "backup-postgres",
                "healthcheck-api",
                "healthcheck-tls",
                "deploy-migrate",
            ];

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

            await test.step("At least one synced task is visible on the dashboard", async () => {
                await page.goto("/tasks");
                await expect(page.getByRole("heading", { name: "Tasks", level: 1 })).toBeVisible();
                // Just one is enough: the API-side assertion above is
                // the load-bearing one; the dashboard probe confirms
                // the dash → API → DB read path.
                await expect(page.getByText("deploy-migrate").first()).toBeVisible({
                    timeout: 10_000,
                });
            });

            // healthcheck-tls runs ~1.3s and always exits 0; the demo's
            // deploy-migrate sleeps up to two minutes, past the deadline below.
            const runTask = matchedTasks.find((t) => t.name === "healthcheck-tls");
            expect(runTask, "healthcheck-tls missing in sync output").toBeDefined();

            await test.step("Trigger healthcheck-tls via the dispatch endpoint", async () => {
                const res = await page.request.post(
                    `/api/v1/orgs/${orgId}/runners/${runnerId}/tasks/${runTask!.id}/dispatch`,
                    { data: {} },
                );
                expect(
                    res.ok() || res.status() === 202,
                    `dispatch failed: ${res.status()} ${await res.text()}`,
                ).toBeTruthy();
            });

            await test.step("Run reaches terminal status 'ok'", async () => {
                await waitFor(
                    async () => {
                        const res = await page.request.get(
                            `/api/v1/orgs/${orgId}/tasks/${runTask!.id}/runs?limit=10`,
                        );
                        if (!res.ok()) return undefined;
                        const body = (await res.json()) as {
                            runs: RunRow[];
                        };
                        // Terminal vocab is locked to the Station's domain enum
                        // (internal/domain/run.go): ok | err | stopped |
                        // timeout | crashed. We assert "ok" exactly; anything
                        // else is a real failure, not a polling miss.
                        const terminal = body.runs.find((e) =>
                            ["ok", "err", "stopped", "timeout", "crashed"].includes(e.status),
                        );
                        if (!terminal) return undefined;
                        expect(terminal.status, `run finished but status=${terminal.status}`).toBe(
                            "ok",
                        );
                        return terminal;
                    },
                    30_000,
                    500,
                    "run did not reach terminal status within 30s",
                );
            });
        } finally {
            await cleanup();
        }
    });
});

/**
 * Poll `probe` every `intervalMs` until it returns a truthy value or
 * `timeoutMs` elapses. Returns the truthy value; throws with `message` on
 * timeout. Plain Playwright `expect.poll` is awkward when the predicate
 * must return *the matched value* for downstream use.
 */
async function waitFor<T>(
    probe: () => Promise<T | undefined>,
    timeoutMs: number,
    intervalMs: number,
    message: string,
): Promise<T> {
    const deadline = Date.now() + timeoutMs;
    let lastErr: unknown;
    while (Date.now() < deadline) {
        try {
            const v = await probe();
            if (v !== undefined && v !== null && v !== false) return v;
        } catch (err) {
            lastErr = err;
        }
        await new Promise((r) => setTimeout(r, intervalMs));
    }
    throw new Error(`${message}${lastErr ? ` (last error: ${String(lastErr)})` : ""}`);
}
