// runStory says, for any run, how it went, why, and what can be done about
// it. It is the only place the run page decides that; the header, the strip
// under it and the state panel only render what it returns. Keyed off the
// station's statuses (domain.ExecutionStatus) and end reasons
// (domain.EndReason in apps/backend/internal/domain/execution.go). An end
// reason this file doesn't know still reads sensibly (getEndReasonText).

import {
    CircleCheck,
    CircleSlash,
    CircleX,
    Clock,
    Hand,
    Hourglass,
    LoaderCircle,
    Send,
    Square,
    TimerOff,
    Unplug,
    Ban,
} from "@lucide/svelte";
import type { Component } from "svelte";
import { isTerminalExecStatus } from "@runwisp/station-common";
import { formatDuration } from "@runwisp/ui/utils/format.js";
import { getEndReasonText, getExitCodeText } from "./status-display.js";
import type { TaskRun } from "./types.js";

export type StoryTone = "calm" | "info" | "muted" | "warn" | "danger";

/**
 * What fills the page under the header: the log, or a panel for a run that
 * has no log yet (waiting) or never will (never-ran).
 */
export type StoryBody = "console" | "waiting" | "never-ran";

export interface StoryStop {
    label: string;
    confirmTitle: string;
    confirmText: string;
    confirmLabel: string;
}

export interface RunStory {
    /** The outcome, read with the clock that follows it: "Failed after" 3s. */
    headline: string;
    /** Which time follows the headline: the run's duration, the wait since it was queued, or none. */
    clock: "run" | "wait" | null;
    tone: StoryTone;
    icon: Component;
    /** The icon spins: something is happening right now. */
    busy: boolean;
    /** One sentence of why, when the headline alone doesn't say it. */
    why?: string;
    /** The log's last error line explains this outcome: quote it. */
    quote: boolean;
    /** Show the exit code beside the headline. */
    showExit: boolean;
    body: StoryBody;
    /** The state panel's heading (waiting and never-ran bodies); why is its detail. */
    panelTitle?: string;
    /** The Stop (or Cancel) action, when it applies. */
    stop: StoryStop | null;
    /** A fresh run of the task is a sensible next step. */
    rerun: boolean;
}

export interface StoryContext {
    /** The task's time limit in ms, for a timed-out run. */
    timeoutMs?: number | null;
    /** The runner's own message for a rejected run (terminal timeline event). */
    detail?: string | null;
    /** The run is a service instance's run. */
    service?: boolean;
}

/** Re-dispatches after the first send before the station gives up (timeouts.MaxAckRedispatch + 1). */
const ACK_TRIES = 3;

const STOP: StoryStop = {
    label: "Stop",
    confirmTitle: "Stop this run?",
    confirmText: "The runner is told to stop it now. Output so far is kept.",
    confirmLabel: "Stop",
};
const CANCEL: StoryStop = {
    label: "Cancel",
    confirmTitle: "Cancel this run?",
    confirmText: "It hasn't started, so nothing is interrupted.",
    confirmLabel: "Cancel run",
};

const TITLE_MARK: Record<string, string> = {
    pending: "◌",
    dispatched: "◌",
    running: "●",
    stopping: "●",
    ok: "✓",
    err: "✗",
    timeout: "✗",
    crashed: "✗",
    stopped: "■",
    skip: "–",
};

/** A one-glyph status for the browser tab title. */
export function runTitleMark(run: Pick<TaskRun, "status" | "endReason" | "isFailure">): string {
    // Lost contact is a guess, and a failure the task's rules forgive isn't one.
    if (run.endReason === "connection-lost") return "?";
    if (run.status === "err" && run.isFailure === false) return "✓";
    return TITLE_MARK[run.status] ?? "";
}

/** A run that ended without ever starting: it has no log to load. */
export function runNeverStarted(run: TaskRun): boolean {
    return runStory(run).body === "never-ran";
}

export function runStory(run: TaskRun, ctx: StoryContext = {}): RunStory {
    const story = tell(run, ctx);
    // A run that never started has no duration to read; "after 0s" would be a lie.
    if (run.hasStarted === false && story.clock === "run") story.clock = null;
    // "Failed after" reads on to its clock; without one it ends at "Failed".
    if (!story.clock) story.headline = story.headline.replace(/ (after|in|for)$/, "");
    return story;
}

function tell(run: TaskRun, ctx: StoryContext): RunStory {
    const runner = `runner ${run.runnerId}`;
    const Runner = `Runner ${run.runnerId}`;
    const reason = run.endReason ?? "";
    const started = run.hasStarted !== false;
    const base = {
        busy: false,
        quote: false,
        showExit: false,
        body: "console" as StoryBody,
        stop: null,
        rerun: isTerminalExecStatus(run.status) && !ctx.service,
    };
    const exitWhy = () => {
        const code = run.exitCode;
        if (code == null || code === 0) return undefined;
        const meaning = getExitCodeText(code);
        return meaning ? `${meaning}.` : undefined;
    };
    const never = (
        headline: string,
        tone: StoryTone,
        icon: Component,
        why?: string,
        panelTitle = "This run never started",
    ) => ({
        ...base,
        headline,
        clock: null,
        tone,
        icon,
        why,
        body: "never-ran" as StoryBody,
        panelTitle,
    });

