import { z } from "zod";
import type { TaskRunner } from "./types.js";

// The station's CSP forbids eval; skip zod's new Function() probe so it
// doesn't log a CSP violation on every page load.
z.config({ jitless: true });

// Loose on purpose: a row the user is still filling in (no name yet, a blank
// port) must load back into the form. saveRulesSchema below rejects it at save.
const taskKeyValueSchema = z.object({
    key: z.string(),
    value: z.string(),
});

// What a Station script can run. A runwisp.toml task that runs its TOML's
// command has no script at all (the API omits it); dispatch asks the daemon
// for that task by name, which is never a choice in the editor.
const taskExecutionTypeSchema = z.enum(["container", "shell", "http", "compose"]);
export type TaskExecutionType = z.infer<typeof taskExecutionTypeSchema>;

// ── Container execution ───────────────────────────────────────

// The daemon's wire block is only label/dockerfile (the hub sends the enabled
// blocks alone); the rest is the editor's own bookkeeping, defaulted so a block
// a runner reported (from its runwisp.toml) parses as a user-added one.
let blockSeq = 0;
const dockerfileBlockSchema = z.object({
    id: z.string().default(() => `reported-${++blockSeq}`),
    label: z.string(),
    reason: z.string().default(""),
    dockerfile: z.string(),
    enabled: z.boolean(),
    autoDetected: z.boolean().default(false),
    // Edited by the user: kept when its detection goes away.
    modified: z.boolean().default(false),
    // Toggled or edited by the user: kept when its detection goes away.
    pinned: z.boolean().default(false),
    // Package names an unmodified block contributes to the one batched install
    // layer. Unset for a block whose install is a full RUN command.
    managedPackages: z
        .object({
            apk: z.string().optional(),
            apt: z.string().optional(),
        })
        .optional(),
});

export type DockerfileBlock = z.infer<typeof dockerfileBlockSchema>;

const volumeMountSchema = z.object({
    host: z.string(),
    container: z.string(),
    readonly: z.boolean().default(false),
});

export type VolumeMount = z.infer<typeof volumeMountSchema>;

const portMappingSchema = z.object({
    // A cleared field is NaN in the editor and null in the JSON.
    host: z.number().catch(NaN),
    container: z.number().catch(NaN),
    protocol: z.enum(["tcp", "udp"]).default("tcp"),
});

export type PortMapping = z.infer<typeof portMappingSchema>;

const taskContainerExecutionSchema = z.object({
    type: z.literal("container"),
    script: z.string(),
    baseImage: z.string().default(""),
    blocks: z.array(dockerfileBlockSchema).optional(),
    env: z.array(taskKeyValueSchema).optional(),
    volumes: z.array(volumeMountSchema).optional(),
    ports: z.array(portMappingSchema).optional(),
    dockerfile: z.string().optional(),
});

export type TaskContainerExecution = z.infer<typeof taskContainerExecutionSchema>;

// ── Shell execution (host-level, requires privilege) ──────────

// The shell and compose schemas mirror the runwisp.v1 wire spec
// (ShellSpec, ComposeSpec, ... in apps/backend/internal/protocol/daemon/protocol.go):
// those scripts go to the daemon verbatim, and a synced task's resolved script
// arrives in the same shape, so their property names ARE the wire contract.
// Container and HTTP scripts keep the editor's shape and are converted at the
// hub (daemon.WireSpec / StoredScript). wire-specs.test.ts checks them all.
const taskShellExecutionSchema = z.object({
    type: z.literal("shell"),
    script: z.string(),
    shell: z.string().optional(),
    workingDir: z.string().optional(),
    umask: z.string().optional(),
    envBase: z.enum(["inherit", "clean"]).optional(),
});

export type TaskShellExecution = z.infer<typeof taskShellExecutionSchema>;

// ── Compose execution (docker compose service/stack) ──────────

const composeModeSchema = z.enum(["run", "stack", "exec"]);
const composePullSchema = z.enum(["missing", "always", "never"]);

const taskComposeExecutionSchema = z.object({
    type: z.literal("compose"),
    file: z.string().min(1, "The compose file is empty."),
    projectName: z.string(),
    service: z.string().optional(),
    mode: composeModeSchema,
    profiles: z.array(z.string()).optional(),
    envFile: z.array(z.string()).optional(),
    workingDir: z.string().optional(),
    withDeps: z.boolean().optional(),
    pull: composePullSchema.optional(),
    servicePorts: z.boolean().optional(),
    command: z.string().optional(),
});

export type TaskComposeExecution = z.infer<typeof taskComposeExecutionSchema>;

// ── HTTP execution ────────────────────────────────────────────

const httpMethodSchema = z.enum(["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"]);

export type HttpMethod = z.infer<typeof httpMethodSchema>;

const taskHttpBodySchema = z.discriminatedUnion("kind", [
    z.object({
        kind: z.literal("none"),
    }),
    z.object({
        kind: z.literal("json"),
        json: z.string().default(""),
    }),
    z.object({
        kind: z.literal("formData"),
        fields: z.array(taskKeyValueSchema).default([]),
    }),
]);

export type TaskHttpBody = z.infer<typeof taskHttpBodySchema>;

const taskHttpExecutionSchema = z.object({
    type: z.literal("http"),
    method: httpMethodSchema,
    url: z.string().min(1, "The URL is empty."),
    headers: z.array(taskKeyValueSchema).optional(),
    body: taskHttpBodySchema.optional(),
});

export type TaskHttpExecution = z.infer<typeof taskHttpExecutionSchema>;

// ── Discriminated union ───────────────────────────────────────

export const taskExecutionSchema = z.discriminatedUnion("type", [
    taskContainerExecutionSchema,
    taskShellExecutionSchema,
    taskHttpExecutionSchema,
    taskComposeExecutionSchema,
]);

export type TaskExecution = z.infer<typeof taskExecutionSchema>;

// What a fresh draft of each type starts as. Scripts default to POSIX sh: a
// container runs them with /bin/sh and the default Alpine image has no bash.
const DEFAULT_SCRIPT = '#!/bin/sh\nset -eu\n\necho "Hello from RunWisp"';
export const EXECUTION_DEFAULTS: Record<TaskExecutionType, TaskExecution> = {
    container: {
        type: "container",
        script: DEFAULT_SCRIPT,
        baseImage: "alpine",
        blocks: [],
        env: [],
        volumes: [],
        ports: [],
    },
    shell: {
        type: "shell",
        script: DEFAULT_SCRIPT,
    },
    http: {
        type: "http",
        method: "POST",
        url: "https://api.example.com/v1/tasks",
        headers: [{ key: "Authorization", value: "Bearer ${TOKEN}" }],
        body: { kind: "json", json: '{\n  "hello": "world"\n}' },
    },
    compose: {
        type: "compose",
        file: "docker-compose.yml",
        projectName: "",
        service: "",
        mode: "run",
    },
};

// ── Save rules ────────────────────────────────────────────────

// Rows the form lets through but every run would fail on ("=value" env,
// mounting "", port 0). Checked before a save, not on load, so a task saved
// before these rules still opens in the form to be fixed.
const port = (side: string) => {
    const error = `the ${side} port must be a whole number from 1 to 65535`;
    return z.number({ error }).int(error).min(1, error).max(65535, error);
};
const namedRows = z.array(z.object({ key: z.string().min(1, "the name is empty") })).optional();
const saveRulesSchema = z.object({
    // Container and shell only: http and compose have no script field.
    script: z
        .string()
        .refine((s) => s.trim() !== "", "The script is empty.")
        .optional(),
    env: namedRows,
    headers: namedRows,
    body: z.object({ fields: namedRows }).optional(),
    volumes: z
        .array(
            z.object({
                host: z.string().trim().min(1, "the host path is empty"),
                container: z.string().trim().min(1, "the container path is empty"),
            }),
        )
        .optional(),
    ports: z.array(z.object({ host: port("host"), container: port("container") })).optional(),
});

const ROWS: Record<string, string> = {
    env: "Environment variable",
    headers: "Header",
    fields: "Form field",
    volumes: "Volume",
    ports: "Port",
};

// The first issue, saying which row it is in: "Port 2: the host port must ...".
function describe(error: z.ZodError): string {
    const issue = error.issues[0];
    if (!issue) return "Invalid task definition JSON";
    const at = issue.path.findIndex((p) => typeof p === "number");
    const row = at > 0 ? ROWS[String(issue.path[at - 1])] : undefined;
    if (row) return `${row} ${Number(issue.path[at]) + 1}: ${issue.message}.`;
    // A refine's message is a whole sentence; zod's own need the field.
    return issue.path.length && issue.code !== "custom"
        ? `${issue.path.join(".")}: ${issue.message}`
        : issue.message;
}

export function parseExecution(
    text: string,
): { ok: true; data: TaskExecution } | { ok: false; error: string } {
    try {
        const parsed = taskExecutionSchema.safeParse(JSON.parse(text));
        return parsed.success
            ? { ok: true, data: parsed.data }
            : { ok: false, error: describe(parsed.error) };
    } catch (err) {
        return { ok: false, error: err instanceof Error ? err.message : "Invalid JSON" };
    }
}

/**
 * A saved script as the editor writes it, so that opening one saved with its
 * keys in another order (through the API) isn't an edit.
 */
export function editorScript(script: Record<string, unknown>): string {
    const parsed = parseExecution(JSON.stringify(script));
    return JSON.stringify(parsed.ok ? parsed.data : script, null, 2);
}

/** The runners that say they can't run containers, named; "" when none. */
export function containerRefusal(runners: TaskRunner[]): string {
    const ids = runners
        .filter((r) => r.capabilities?.container?.available === false)
        .map((r) => r.id);
    return ids.length ? `${ids.join(", ")} can't run containers` : "";
}

/** Why a script can't be saved, in words for the user; null when it can. */
export function scriptProblem(text: unknown): string | null {
    // No script: a runwisp.toml task running its TOML's command.
    if (typeof text !== "string" || !text.trim()) return null;
    const parsed = parseExecution(text);
    if (!parsed.ok) return parsed.error;
    const rules = saveRulesSchema.safeParse(JSON.parse(text));
    return rules.success ? null : describe(rules.error);
}
