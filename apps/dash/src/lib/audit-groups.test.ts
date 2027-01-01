import { expect, mock, test } from "bun:test";
import type { AuditEvent } from "./audit.js";
import { groupChanges } from "./audit-groups.js";

// audit.ts reaches SvelteKit's navigation, which only exists in a build.
void mock.module("$app/navigation", () => ({ goto: () => {} }));
const { actionText } = await import("./audit.js");

const ev = (id: string, targetId: string, sec: number, fields = ["timeout"]): AuditEvent => ({
    id,
    at: new Date(Date.UTC(2026, 0, 1, 0, 0, sec)).toISOString(),
    actorKind: "user",
    actorUserId: "u1",
    action: "task.update",
    targetId,
    details: { fields },
});

test("groupChanges folds one save across runners", () => {
    const groups = groupChanges([
        ev("e5", "a", 30),
        ev("e4", "b", 29), // same save as e5
        ev("e3", "a", 28), // a again: a new save
        ev("e2", "b", 27, ["env"]), // other fields
        ev("e1", "c", 10), // too long before e2
    ]);
    expect(groups.map((g) => [g.event.id, g.targetIds])).toEqual([
        ["e5", ["a", "b"]],
        ["e3", ["a"]],
        ["e2", ["b"]],
        ["e1", ["c"]],
    ]);
});

test.each([
    "task.rename",
    "check_in.create",
    "check_in.update",
    "check_in.delete",
    "check_in.key_rotate",
    "check_in.remove_machine",
    "check_in.remove_machines",
])("the audit log says %s in words", (action) => {
    expect(actionText({ ...ev("e1", "a", 0), action })).not.toBe(action);
});
