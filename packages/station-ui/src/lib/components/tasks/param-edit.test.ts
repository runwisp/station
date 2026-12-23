import { expect, test } from "bun:test";
import {
    paramChoicesError,
    paramDefaultError,
    paramNameError,
    paramProblem,
    paramProblems,
    toDefinition,
    withoutValue,
} from "./param-edit.js";
import { taskParams } from "./params.js";
import type { TaskSchedule } from "./types.js";

const shell = JSON.stringify({ type: "shell", script: "echo" });
const http = JSON.stringify({ type: "http", method: "GET", url: "https://example.com" });
const nightly = (input?: string) =>
    ({ id: "1", cron: "0 3 * * *", timezone: "UTC", enabled: true, input }) as TaskSchedule;

test("an edit taken back equals the saved definition", () => {
    // As the API answers: keys sorted, order left out when 0.
    const saved = {
        "--limit": { kind: "option", type: "number", default: "10", order: 1 },
        REGION: { kind: "env", type: "string", required: true, choices: ["eu", "us"] },
    };
    const params = taskParams({ inputDefinition: saved });
    expect(JSON.stringify(toDefinition(params))).toBe(JSON.stringify(saved));
    const moved = toDefinition([...params].reverse());
    expect(taskParams({ inputDefinition: moved }).map(([n]) => n)).toEqual(["--limit", "REGION"]);
    expect(JSON.stringify(toDefinition(taskParams({ inputDefinition: moved }).reverse()))).toBe(
        JSON.stringify(saved),
    );
    // A flag keeps none of what it can't have.
    expect(
        toDefinition([["-f", { kind: "flag", type: "number", required: true, choices: ["1"] }]]),
    ).toEqual({ "-f": { kind: "flag", type: "string" } });
});

test("an edited parameter's own value goes", () => {
    expect(JSON.parse(withoutValue('{"A":"1","B":"2"}', "A"))).toEqual({ B: "2" });
    expect(withoutValue(undefined, "A")).toBe("{}");
});

test("parameter fields", () => {
    expect(paramNameError("REGION", { kind: "env" }, [])).toBe("");
    expect(paramNameError("REGION", { kind: "env" }, ["REGION"])).toBe("Already used");
    for (const name of ["", "1A", "a-b", "PATH", "LD_PRELOAD"])
        expect(paramNameError(name, { kind: "env" }, [])).not.toBe("");
    expect(paramNameError("--limit=", { kind: "option" }, [])).toBe("");
    expect(paramNameError("limit", { kind: "option" }, [])).not.toBe("");
    expect(paramNameError("the source", { kind: "arg" }, [])).toBe("");
    expect(paramDefaultError({ type: "number", required: true })).toBe("");
    expect(paramDefaultError({ type: "number", default: "ten" })).toBe("Must be a number");
    expect(paramDefaultError({ choices: ["eu"], default: "us" })).not.toBe("");
    expect(paramChoicesError({ type: "number", choices: ["1", "two"] })).toBe("Must be numbers");
});

test("what would make a run fail", () => {
    const inputDefinition = {
        SOURCE: { kind: "env", required: true },
        out: { kind: "arg", order: 1 },
        mode: { kind: "arg", required: true, default: "fast", order: 2 },
    };
    const task = { inputDefinition, defaultInput: "{}", script: shell, kind: "task" as const };
    // Run now asks for it; a schedule has to have it.
    expect(Object.keys(paramProblems(task, []))).toEqual(["mode"]);
    expect(paramProblem(task, [nightly()])).toBe("SOURCE: Needs a default for scheduled runs");
    expect(Object.keys(paramProblems(task, [nightly('{"SOURCE":"db"}')]))).toEqual(["mode"]);
    expect(
        Object.keys(paramProblems({ ...task, defaultInput: '{"SOURCE":"db"}' }, [nightly()])),
    ).toEqual(["mode"]);
    expect(Object.keys(paramProblems({ ...task, script: http }, []))).toEqual(["out", "mode"]);
    // A runwisp.toml command's own parameters, and a service has none.
    expect(paramProblem({ ...task, script: "" }, [nightly()])).toBeNull();
    expect(paramProblem({ ...task, kind: "service" }, [nightly()])).toBeNull();
});
