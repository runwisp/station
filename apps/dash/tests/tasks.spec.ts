import { randomUUID } from "crypto";
import { test, expect } from "./fixtures";
import { seedRunner } from "./test-utils";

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

        await test.step("Seed a runner via the API", () => seedRunner(page, runnerId));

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

            // The "Create task" button lives in the bar pinned to the bottom.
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

    test("one task across two runners: one row, one page, edits reach both", async ({
        authenticatedPage: page,
    }) => {
        const runnerIds = [`ta-${randomUUID().slice(0, 8)}`, `tb-${randomUUID().slice(0, 8)}`];
        const taskName = `multi-${randomUUID().slice(0, 8)}`;
        let orgId = "";

        await test.step("Seed two runners via the API", async () => {
            for (const id of runnerIds) orgId = await seedRunner(page, id);
        });

        await test.step("Create the task on both runners: one page", async () => {
            await page.goto("/tasks/new");
            await page.getByLabel("Name", { exact: true }).fill(taskName);
            // One runner is preselected; tick whichever is still unticked.
            for (const id of runnerIds) {
                await page.getByRole("checkbox", { name: new RegExp(id) }).check();
            }
            await page.getByRole("button", { name: "Create on 2 runners" }).click();

            await page.waitForURL(/\/tasks\/[^/?]+\?runners=all/, { timeout: 10000 });
            const picker = page.getByRole("group", { name: "Runners" });
            await expect(picker.getByRole("button", { name: "All" })).toHaveAttribute(
                "aria-pressed",
                "true",
            );
        });

        await test.step("An edit with both runners picked saves to both", async () => {
            await page.getByRole("tab", { name: "Definition" }).click();
            await page.getByLabel("Description").fill("on every runner");
            const bar = page.getByRole("region", { name: "Unsaved edits" });
            await expect(bar).toContainText("Description → all 2 runners");
            await bar.getByRole("button", { name: "Save to all 2 runners" }).click();
            await expect(page.getByText("Saved Description on all 2 runners.")).toBeVisible({
                timeout: 10000,
            });

            const taskId = new URL(page.url()).pathname.split("/").pop();
            const res = await page.request.get(`/api/v1/orgs/${orgId}/tasks/${taskId}/runners`);
            const body = (await res.json()) as {
                tasks: { task: { description?: string } }[];
                differs: string[];
            };
            expect(body.tasks.map((c) => c.task.description)).toEqual([
                "on every runner",
                "on every runner",
            ]);
            expect(body.differs).toEqual([]);
        });

        await test.step("One list row; running it starts one run per runner", async () => {
            await page.goto(`/tasks?q=${taskName}`);
            const rows = page.locator("tbody tr").filter({ hasText: taskName });
            await expect(rows).toHaveCount(1);
            for (const id of runnerIds) await expect(rows).toContainText(id);

            await page.locator("thead").getByRole("checkbox").check();
            // The seeded runners have no daemon, so the runs queue.
            await page.getByRole("button", { name: "Run 1" }).click();
            await expect(page.getByText(/Started 2 runs/)).toBeVisible({ timeout: 10000 });
        });
    });

    test("add, change and remove a task's parameters", async ({ authenticatedPage: page }) => {
        const orgId = await seedRunner(page, `tp-${randomUUID().slice(0, 8)}`);
        const dialog = page.getByRole("dialog");
        const saved = async () => {
            const taskId = new URL(page.url()).pathname.split("/").pop();
            const res = await page.request.get(`/api/v1/orgs/${orgId}/tasks/${taskId}`);
            const body = (await res.json()) as { task: { task: { inputDefinition?: unknown } } };
            return body.task.task.inputDefinition;
        };

        await page.goto("/tasks/new");
        await page.getByLabel("Name", { exact: true }).fill("with-params");
        for (const [name, value] of [
            ["REGION", "eu"],
            ["LIMIT", "10"],
        ]) {
            await page.getByRole("button", { name: "Add parameter" }).click();
            await dialog.getByLabel("Name").fill(name);
            await dialog.getByLabel("Default").fill(value);
            await dialog.getByRole("button", { name: "Add parameter" }).click();
            await expect(dialog).toBeHidden();
        }
        await page.getByRole("button", { name: "Create task" }).click();
        await page.waitForURL(/\/tasks\/[0-9A-Z]{26}$/, { timeout: 10000 });
        expect(await saved()).toEqual({
            REGION: { kind: "env", type: "string", default: "eu" },
            LIMIT: { kind: "env", type: "string", default: "10", order: 1 },
        });

        await page.getByRole("tab", { name: "Definition" }).click();
        await page.getByRole("button", { name: "Remove LIMIT" }).click();
        await page.getByRole("button", { name: /^REGION/ }).click();
        await dialog.getByLabel("Default").fill("us");
        await dialog.getByRole("button", { name: "Change parameter" }).click();
        await page.getByRole("button", { name: /^Save changes/ }).click();
        await expect
            .poll(saved)
            .toEqual({ REGION: { kind: "env", type: "string", default: "us" } });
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
