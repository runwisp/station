import { randomUUID } from "crypto";
import { existsSync } from "node:fs";
import type { Page } from "@playwright/test";
import { test, expect } from "./fixtures";
import { RUNNER_BINARY, startRunner, type RunnerHandle } from "./helpers/runner-process";

interface RunRow {
    id: string;
    status: string;
    trigger: string;
}

const TERMINAL = ["ok", "err", "stopped", "skip", "timeout", "crashed"];

/**
 * Station-authored tasks executed by the real `runwisp` daemon: a live log
 * tail while a run is in flight, and a cron schedule firing on its own.
 * Skipped without the daemon binary, like runner-sync.spec.ts.
 */
test.describe("Real runner: live tail and schedules", () => {
    // A `* * * * *` schedule may wait up to a minute for its first fire.
    test.describe.configure({ timeout: 150_000 });
    test.skip(!existsSync(RUNNER_BINARY), `no runwisp binary at ${RUNNER_BINARY}`);

    let runner: RunnerHandle | undefined;
    test.afterEach(async () => {
        await runner?.stop();
        runner = undefined;
    });

    /** Seed a runner, connect the daemon to it, and wait until it is online. */
    async function connectRunner(page: Page, baseURL: string) {
        const me = (await page.request.get("/api/v1/me").then((r) => r.json())) as {
            activeOrgId: string;
        };
        const orgId = me.activeOrgId;
        const runnerId = `e2e-${randomUUID().slice(0, 6)}`;
        const seeded = await page.request.post(`/api/v1/orgs/${orgId}/runners`, {
            data: { id: runnerId },
        });
        expect(seeded.ok(), `runner seed failed: ${seeded.status()}`).toBeTruthy();
        const minted = await page.request.post(`/api/v1/orgs/${orgId}/runners/${runnerId}/tokens`, {
            data: {},
        });
        expect(minted.ok(), `mint token failed: ${minted.status()}`).toBeTruthy();
        const { token } = (await minted.json()) as { token: string };
        runner = startRunner({ stationURL: baseURL, stationToken: token });

        // The daemon syncs its demo TOML tasks once connected.
        await expect
            .poll(
                async () => {
                    const res = await page.request.get(`/api/v1/orgs/${orgId}/runners/${runnerId}`);
                    const body = (await res.json()) as { runner?: { taskNames?: string[] } };
                    return body.runner?.taskNames?.includes("deploy-migrate") ?? false;
                },
                { timeout: 20_000, message: "daemon never synced its tasks" },
            )
            .toBe(true);
        return { orgId, runnerId };
    }

    async function createTask(page: Page, orgId: string, runnerId: string, extra: object) {
        const res = await page.request.post(`/api/v1/orgs/${orgId}/tasks`, {
            data: {
                runnerIds: [runnerId],
                name: `live-${randomUUID().slice(0, 8)}`,
                kind: "task",
                ...extra,
            },
        });
        expect(res.ok(), `create task failed: ${res.status()} ${await res.text()}`).toBeTruthy();
        return ((await res.json()) as { tasks: { task: { id: string } }[] }).tasks[0].task.id;
    }

    function runs(page: Page, orgId: string, taskId: string) {
        return page.request
            .get(`/api/v1/orgs/${orgId}/tasks/${taskId}/runs?limit=10`)
            .then((r) => r.json() as Promise<{ runs: RunRow[] }>)
            .then((b) => b.runs);
    }

    test("the run page tails the log while the run is in flight", async ({
        authenticatedPage: page,
        baseURL,
    }) => {
        const { orgId, runnerId } = await connectRunner(page, baseURL!);
        const taskId = await createTask(page, orgId, runnerId, {
            script: {
                type: "shell",
                script: "for i in $(seq 1 30); do echo tick-$i; sleep 1; done",
            },
        });

        const runId = await test.step("Dispatch the task", async () => {
            const res = await page.request.post(
                `/api/v1/orgs/${orgId}/runners/${runnerId}/tasks/${taskId}/dispatch`,
                { data: {} },
            );
            expect(res.ok(), `dispatch failed: ${res.status()}`).toBeTruthy();
            return ((await res.json()) as { runId: string }).runId;
        });

        await test.step("Lines stream in while it runs", async () => {
            await page.goto(`/tasks/${taskId}/runs/${runId}`);
            await expect(page.getByText("tick-2", { exact: true })).toBeVisible({
                timeout: 20_000,
            });
            // A later line arriving without a reload is the live tail at work.
            await expect(page.getByText("tick-5", { exact: true })).toBeVisible({
                timeout: 15_000,
            });
            const run = (await runs(page, orgId, taskId)).find((e) => e.id === runId);
            expect(run?.status, "the run should still be in flight").toBe("running");
        });
    });

    test("a cron schedule fires and the run succeeds", async ({
        authenticatedPage: page,
        baseURL,
    }) => {
        const { orgId, runnerId } = await connectRunner(page, baseURL!);
        const taskId = await createTask(page, orgId, runnerId, {
            script: { type: "shell", script: "echo scheduled-ok" },
            schedules: [{ cron: "* * * * *", timezone: "UTC" }],
        });

        await expect
            .poll(
                async () => {
                    const run = (await runs(page, orgId, taskId)).find(
                        (e) => e.trigger === "schedule" && TERMINAL.includes(e.status),
                    );
                    return run?.status;
                },
                { timeout: 120_000, intervals: [2_000], message: "no scheduled run finished" },
            )
            .toBe("ok");

        await page.goto(`/tasks/${taskId}`);
        await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    });
});
