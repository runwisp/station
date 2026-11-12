import { z } from "zod";

// The station's CSP forbids eval; skip zod's new Function() probe so it
// doesn't log a CSP violation on every page load.
z.config({ jitless: true });

const taskKeyValueSchema = z.object({
    key: z.string().min(1),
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
    host: z.number().int().min(1).max(65535),
    container: z.number().int().min(1).max(65535),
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
    file: z.string().min(1),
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
    url: z.string().min(1),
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
