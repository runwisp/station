import { expect, test } from "bun:test";
import {
    EXECUTION_DEFAULTS,
    editorScript,
    parseExecution,
    scriptProblem,
} from "./task-script-schema.js";

const container = (patch: object) => JSON.stringify({ ...EXECUTION_DEFAULTS.container, ...patch });

test("scriptProblem names the row a run would fail on", () => {
    expect(scriptProblem("")).toBeNull();
    expect(scriptProblem(container({}))).toBeNull();
    expect(scriptProblem(container({ script: " \n" }))).toBe("The script is empty.");
    expect(scriptProblem(JSON.stringify({ type: "shell", script: "" }))).toBe(
        "The script is empty.",
    );
    expect(scriptProblem(container({ env: [{ key: "", value: "orphan" }] }))).toBe(
        "Environment variable 1: the name is empty.",
    );
    expect(
        scriptProblem(
            container({
                volumes: [
                    { host: "/tmp/a", container: "/a" },
                    { host: " ", container: "/b" },
                ],
            }),
        ),
    ).toBe("Volume 2: the host path is empty.");
    for (const host of [0, 99999, null, 80.5])
        expect(scriptProblem(container({ ports: [{ host, container: 80 }] }))).toBe(
            "Port 1: the host port must be a whole number from 1 to 65535.",
        );
});

test("a row still being filled in loads back into the editor", () => {
    const parsed = parseExecution(
        container({ env: [{ key: "", value: "x" }], ports: [{ host: null, container: 80 }] }),
    );
    expect(parsed.ok).toBe(true);
    if (parsed.ok && parsed.data.type === "container")
        expect(parsed.data.ports?.[0]?.host).toBeNaN();
});

test("a script loads the same whatever order its keys were saved in", () => {
    const text = editorScript({ script: "echo hi", type: "shell" });
    expect(text).toBe(JSON.stringify({ type: "shell", script: "echo hi" }, null, 2));
    expect(JSON.parse(editorScript({ type: "later" }))).toEqual({ type: "later" });
});
