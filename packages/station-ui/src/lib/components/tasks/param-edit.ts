import { ownValues, paramDefaults, paramError, taskParams } from "./params.js";
import { parseExecution } from "./task-script-schema.js";
import type { Task, TaskParam, TaskSchedule } from "./types.js";

// What the parameter editor (TaskParams, ParamDialog) and the save checks share.

/** How a parameter reaches the script; a definition without a kind means arg. */
export const PARAM_KINDS = [
    { value: "env", label: "Environment variable" },
    { value: "arg", label: "Argument" },
    { value: "option", label: "Option" },
    { value: "flag", label: "Flag" },
] as const;
type ParamKind = (typeof PARAM_KINDS)[number]["value"];

export const paramKind = (p: TaskParam) => (p.kind || "arg") as ParamKind;

/**
 * The definition params make in this order. Keys and fields come in the order
 * the API answers with, so an edit taken back compares equal to the saved one.
 */
export function toDefinition(params: [string, TaskParam][]): Record<string, TaskParam> {
    const rows = params.map(([name, p], order): [string, TaskParam] => {
        const flag = p.kind === "flag";
        const choices = !flag && p.choices?.length ? p.choices : undefined;
        return [
            name,
            {
                kind: paramKind(p),
                type: flag ? "string" : p.type || "string",
                ...(p.required && !flag && { required: true }),
                ...(p.default !== undefined && { default: p.default }),
                ...(choices && { choices }),
                ...(choices && p.allowCustom && { allowCustom: true }),
                ...(p.description && { description: p.description }),
                ...(order > 0 && { order }),
            },
        ];
    });
    return Object.fromEntries(rows.sort(([a], [b]) => (a < b ? -1 : 1)));
}

/**
 * The task's own values without name's: an edited parameter's default is the
 * whole answer, and a removed one must not reach the run.
 */
export function withoutValue(defaultInput: string | undefined, name: string): string {
    const { [name]: _gone, ...rest } = ownValues(defaultInput);
    return JSON.stringify(rest, null, 2);
}

/** Whether the script takes only environment variables: a container's entrypoint and an HTTP request have no arguments. */
export function envOnly(script: string | undefined): boolean {
    const parsed = parseExecution(script ?? "");
    return parsed.ok && (parsed.data.type === "container" || parsed.data.type === "http");
}

// The variables the daemon refuses from Station, as each changes how the
// loader, the shell or an interpreter starts (reservedInputEnv* in its
// dispatch_resolver.go). A run with one would fail.
const RESERVED_ENV =
    /^(LD_|DYLD_|BASH_FUNC_|GIT_CONFIG)|^(PATH|IFS|ENV|BASH_ENV|SHELLOPTS|BASHOPTS|PS4|PROMPT_COMMAND|PERL5OPT|PERL5LIB|PERLLIB|PYTHONPATH|PYTHONSTARTUP|PYTHONHOME|NODE_OPTIONS|NODE_PATH|RUBYOPT|RUBYLIB|GIT_SSH_COMMAND|GIT_SSH|GIT_EXEC_PATH)$/;

/** Why a parameter can't have this name, or "" when it can. */
export function paramNameError(name: string, p: TaskParam, taken: string[]): string {
    const kind = paramKind(p);
    if (taken.includes(name)) return "Already used";
    // An argument's name is only its label.
    if (kind === "arg") return name.trim() ? "" : "Needs a name";
    if (kind === "option" || kind === "flag")
        return /^-[^\s\0]+$/.test(name) ? "" : "Must start with - and have no spaces";
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name))
        return "Only letters, digits and _, not starting with a digit";
    return RESERVED_ENV.test(name) ? "Reserved by the system" : "";
}

/** Why the default can't be the parameter's, or "" when it can. */
export const paramDefaultError = (p: TaskParam) =>
    p.default ? paramError({ ...p, required: false }, p.default) : "";

/** Why the choices don't fit the type, or "" when they do. */
export const paramChoicesError = (p: TaskParam) =>
    p.type === "number" && p.choices?.some((c) => paramError({ type: "number" }, c))
        ? "Must be numbers"
        : "";

/** What a task's parameters are checked against. */
type ParamTask = Pick<Task, "inputDefinition" | "defaultInput" | "script" | "kind">;

/**
 * What would make the runs fail or drop a value, by parameter. A
 * service takes no parameters, and a runwisp.toml task without a script runs
 * its TOML's command with the TOML's parameters.
 */
export function paramProblems(task: ParamTask, schedules: TaskSchedule[]) {
    const out: Record<string, string> = {};
    if (task.kind === "service" || !task.script) return out;
    const params = taskParams(task);
    const defaults = paramDefaults(task);
    const noArgs = envOnly(task.script);
    let blankArg = false;
    for (const [name, p] of params) {
        const kind = paramKind(p);
        const needsValue = p.required && kind !== "flag" && !defaults[name];
        const unscheduled = schedules.some((s) => s.enabled && !ownValues(s.input)[name]);
        out[name] =
            (noArgs && kind !== "env" && "This script only takes environment variables") ||
            (kind === "env" && paramNameError(name, p, [])) ||
            paramChoicesError(p) ||
            paramDefaultError({ ...p, default: defaults[name] }) ||
            (needsValue && unscheduled && "Needs a default for scheduled runs") ||
            // Left out, an argument shifts the ones after it.
            (kind === "arg" && p.required && blankArg && "Must come before optional arguments") ||
            "";
        if (!out[name]) delete out[name];
        if (kind === "arg" && !p.required && !defaults[name]) blankArg = true;
    }
    return out;
}

/** The first of paramProblems as one line; null when there is none. */
export function paramProblem(task: ParamTask, schedules: TaskSchedule[]): string | null {
    const first = Object.entries(paramProblems(task, schedules))[0];
    return first ? `${first[0]}: ${first[1]}` : null;
}
