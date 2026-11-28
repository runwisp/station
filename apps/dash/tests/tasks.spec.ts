import { randomUUID } from "crypto";
import { test, expect } from "./fixtures";

/**
 * Cover task CRUD against a real runner.
 *
 * The TaskCreatePage's "Create task" primary action only enables when a
 * runner is selected; the first usable runner is preselected. Seeding a runner
 * via the API keeps this spec scoped to the task surface rather than
 * re-running the connect-runner wizard for every assertion.
 */
test.describe("Tasks", () => {
    test("create a task, see it in the list, and delete it", async ({
        authenticatedPage: page,
    }) => {
        // Runner ids are capped at 32 chars.
        const runnerId = `tr-${randomUUID().slice(0, 8)}`;
        const taskName = `task-${randomUUID().slice(0, 8)}`;

        await test.step("Seed a runner via the API", async () => {
            const me = await page.request
                .get("/api/v1/me")
                .then((r) => r.json() as Promise<{ activeOrgId: string }>);

            const res = await page.request.post(`/api/v1/orgs/${me.activeOrgId}/runners`, {
                data: {
                    id: runnerId,
                },
            });
            expect(res.ok(), `runner seed failed: ${res.status()}`).toBeTruthy();
        });

        await test.step("Open the create-task form", async () => {
            await page.goto("/tasks");
            await expect(page.getByRole("heading", { name: "Tasks", level: 1 })).toBeVisible();
            // The header CTA and the empty-state CTA both open the form.
            await page
                .getByRole("button", { name: /new task/i })
                .first()
                .click();
            await page.waitForURL("/tasks/new");
            await expect(page.getByRole("heading", { name: /new task/i })).toBeVisible();
        });

        await test.step("Fill the name and submit", async () => {
            await page.getByLabel("Name", { exact: true }).fill(taskName);

            // The primary "Create task" button lives in the EntityDetailHeader.
            // It's disabled until a name and a runner are set; the first
            // usable runner comes preselected.
            const createBtn = page.getByRole("button", { name: /create task/i });
            await expect(createBtn).toBeEnabled();
            await createBtn.click();

            await page.waitForURL(/\/tasks\/[0-9A-Z]{26}$/, { timeout: 10000 });
            await page.goto("/tasks");
        });

        await test.step("New task appears in the list", async () => {
            await expect(page.getByText(taskName)).toBeVisible({ timeout: 10000 });
        });

        await test.step("Delete the task via the row dropdown", async () => {
            const row = page.locator('tr, [role="row"]').filter({ hasText: taskName });
            const dropdown = row.getByRole("button", { name: /^Actions for / });
            await dropdown.scrollIntoViewIfNeeded();
            await dropdown.click();

            await page.getByRole("menuitem", { name: /^delete$/i }).click();

            // A single delete names the task (runner/task).
            await expect(
                page.getByRole("heading", { name: new RegExp(`^Delete .*${taskName}\\?$`) }),
            ).toBeVisible();
            await page.getByRole("button", { name: /^delete$/i }).click();

            await expect(page.getByText(taskName)).not.toBeVisible({ timeout: 10000 });
        });
    });

    test("create a task on two runners and run both from the list", async ({
        authenticatedPage: page,
    }) => {
        const runnerIds = [`ta-${randomUUID().slice(0, 8)}`, `tb-${randomUUID().slice(0, 8)}`];
        const taskName = `multi-${randomUUID().slice(0, 8)}`;

        await test.step("Seed two runners via the API", async () => {
            const me = await page.request
                .get("/api/v1/me")
                .then((r) => r.json() as Promise<{ activeOrgId: string }>);
            for (const id of runnerIds) {
                const res = await page.request.post(`/api/v1/orgs/${me.activeOrgId}/runners`, {
                    data: { id },
                });
                expect(res.ok(), `runner seed failed: ${res.status()}`).toBeTruthy();
            }
        });

        await test.step("Create the task on both runners", async () => {
            await page.goto("/tasks/new");
            await page.getByLabel("Name", { exact: true }).fill(taskName);
            // One runner is preselected; tick whichever is still unticked.
            for (const id of runnerIds) {
                await page.getByRole("checkbox", { name: new RegExp(id) }).check();
            }
            await page.getByRole("button", { name: "Create on 2 runners" }).click();

            await page.waitForURL(`/tasks?q=${taskName}`, { timeout: 10000 });
            for (const id of runnerIds) {
                await expect(
                    page.locator('tr, [role="row"]').filter({ hasText: id }),
                ).toBeVisible();
            }
        });

        await test.step("Select both and run them", async () => {
            await page.locator("thead").getByRole("checkbox").check();
            await page.getByRole("button", { name: "Run 2" }).click();
            await expect(page.getByText(/Started 2 runs/)).toBeVisible({ timeout: 10000 });
        });
    });

    test("/tasks/new disables Create task when no runners exist", async ({
        authenticatedPage: page,
    }) => {
        // Fresh org from the fixture: no runners. The form should mount but
        // the primary action stays disabled, telling the user they need a
        // runner first.
        await page.goto("/tasks/new");
        await expect(page.getByRole("heading", { name: /new task/i })).toBeVisible();

        await page.getByLabel("Name", { exact: true }).fill("orphan-task");
        await expect(page.getByRole("button", { name: /create task/i })).toBeDisabled();
    });
});
