// The dashboard's execution schema must take every script the station stores,
// field for field: a synced task's resolved script is shown (and overridden)
// through it, and a station-authored script is dispatched from it. For shell,
// compose a stored script is the runwisp.v1 spec itself (ShellSpec,
// ComposeSpec, ... in apps/backend/internal/protocol/daemon/protocol.go), so
// the golden fixtures copied from the daemon's spec are checked too. Container
// and HTTP scripts are stored in the editor's own shape and converted at the
// hub (daemon.WireSpec / StoredScript in spec.go, tested there), so the
// examples below are in that shape. Parsing must succeed and keep every key; a
// dropped key means the schema has drifted.

import { test } from "bun:test";
import { taskExecutionSchema } from "./task-script-schema.js";
// The fixtures that carry a spec (specsOf in codec_test.go).
import dispatch from "../../../../../../apps/backend/internal/protocol/daemon/testdata/v1/execution_dispatch.json";
import serviceApply from "../../../../../../apps/backend/internal/protocol/daemon/testdata/v1/service_apply.json";
import tasksSync from "../../../../../../apps/backend/internal/protocol/daemon/testdata/v1/tasks_sync.json";

test("wire specs parse without dropping fields", () => {
    const specs: unknown[] = [
        {
            type: "shell",
            script: "echo hi",
            shell: "/bin/bash",
            workingDir: "/srv",
            umask: "0022",
            envBase: "clean",
        },
        {
            type: "container",
            script: "echo hi",
            baseImage: "alpine",
            blocks: [{ label: "curl", dockerfile: "RUN apk add curl", enabled: true }],
            env: [{ key: "A", value: "1" }],
            volumes: [{ host: "./data", container: "/data", readonly: true }],
            ports: [{ host: 8080, container: 80, protocol: "tcp" }],
            dockerfile: "FROM alpine",
        },
        {
            type: "compose",
            file: "compose.yml",
            projectName: "app",
            service: "web",
            mode: "exec",
            profiles: ["prod"],
            envFile: [".env"],
            workingDir: "/srv/app",
            withDeps: true,
            pull: "never",
            servicePorts: true,
            command: "php artisan schedule:run",
        },
        {
            type: "http",
            method: "POST",
            url: "https://example.com",
            headers: [{ key: "Authorization", value: "Bearer x" }],
            body: { kind: "json", json: "{}" },
        },
        // Omitted optional wire fields still parse.
        {
            type: "container",
            script: "echo hi",
            blocks: [{ label: "x", dockerfile: "", enabled: false }],
        },
        { type: "compose", file: "compose.yml", projectName: "app", mode: "run" },
    ];

    const converted = new Set(["container", "http"]);
    specs.push(
        ...[
            dispatch.data.spec,
            serviceApply.data.spec,
            ...tasksSync.data.tasks.map((t) => t.spec),
        ].filter((s) => !converted.has(s.type)),
    );

    // Every key of the wire value is still there after parsing.
    const dropped = (wire: unknown, parsed: unknown, path: string): string[] => {
        if (!wire || typeof wire !== "object") return [];
        return Object.entries(wire).flatMap(([key, value]) =>
            parsed && typeof parsed === "object" && key in parsed
                ? dropped(value, (parsed as Record<string, unknown>)[key], `${path}.${key}`)
                : [`${path}.${key}`],
        );
    };

    let failed = 0;
    for (const spec of specs) {
        const result = taskExecutionSchema.safeParse(spec);
        const problems = result.success
            ? dropped(spec, result.data, "spec").map((p) => `drops ${p}`)
            : result.error.issues.map((i) => `${i.path.join(".")}: ${i.message}`);
        if (problems.length) {
            failed++;
            console.error(`FAIL ${JSON.stringify(spec)}\n  ${problems.join("\n  ")}`);
        }
    }
    if (failed) throw new Error(`${failed} wire spec(s) don't fit the execution schema`);
});
