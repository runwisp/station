import { expect, test } from "bun:test";
import { changedValues, paramDefaults, paramError, taskParams } from "./params.js";

test("task parameters", () => {
    const task = {
        inputDefinition: {
            region: { choices: ["eu", "us"], default: "eu", order: 2 },
            dry: { kind: "flag", order: 1 },
            count: { type: "number", required: true },
        },
        defaultInput: JSON.stringify({ region: "us" }),
    };
    expect(taskParams(task).map(([n]) => n)).toEqual(["count", "dry", "region"]);
    // The task's own value beats the declared default; a flag is true or false.
    const defaults = paramDefaults(task);
    expect(defaults).toEqual({ count: "", dry: "false", region: "us" });
    expect(changedValues({ ...defaults, count: "3" }, defaults)).toEqual({ count: "3" });

    const def = task.inputDefinition;
    expect(paramError(def.count, "")).toBe("Required");
    expect(paramError(def.count, "1.5e3")).toBe("");
    expect(paramError(def.count, "0x10")).not.toBe("");
    expect(paramError(def.region, "ap")).not.toBe("");
    expect(paramError({ ...def.region, allowCustom: true }, "ap")).toBe("");
    expect(paramError(def.dry, "")).toBe("");
    // Emptying a default passes "", which isn't a number or a choice.
    expect(paramError({ type: "number", default: "1" }, "")).not.toBe("");
    expect(paramError(def.region, "")).not.toBe("");
    expect(paramError({ default: "x" }, "")).toBe("");
});
