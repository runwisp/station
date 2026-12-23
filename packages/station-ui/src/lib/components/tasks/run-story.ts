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
import {
    getEndReasonText,
    getExitCodeText,
    getStatusDisplay,
    NEVER_CONNECTED,
} from "./status-display.js";
import type { TaskRun } from "./types.js";

type StoryTone = "calm" | "info" | "muted" | "warn" | "danger";

/**
 * What fills the page under the header: the log, or a panel for a run that
 * has no log yet (waiting) or never will (never-ran).
 */
type StoryBody = "console" | "waiting" | "never-ran";

interface StoryStop {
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

interface StoryContext {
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
    // A finished run leads with the word the runs lists show for it, so
    // "Rejected by runner" reads "Failed: rejected by runner". A failure the
    // task's rules forgive keeps its calm headline: it isn't one.
    const { label } = getStatusDisplay(run.status);
    const forgiven = run.status === "err" && run.isFailure === false;
    if (isTerminalExecStatus(run.status) && !forgiven && !story.headline.startsWith(label))
        story.headline = `${label}: ${story.headline[0].toLowerCase()}${story.headline.slice(1)}`;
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
        if (code == null && run.signal) return `Killed by ${run.signal}.`;
        if (code == null || code === 0) return undefined;
        const meaning = getExitCodeText(code);
        return meaning ? `${meaning}.` : undefined;
    };
    const forgiven = () => ({
        ...base,
        headline:
            run.exitCode != null && run.exitCode > 0
                ? `Exited with code ${run.exitCode} after`
                : "Ended after",
        clock: "run" as const,
        tone: "calm" as StoryTone,
        icon: CircleCheck,
        why: "This task's failure rules don't count it as a failure.",
    });
    const never = (headline: string, tone: StoryTone, icon: Component, why?: string) => ({
        ...base,
        headline,
        clock: null,
        tone,
        icon,
        why,
        body: "never-ran" as StoryBody,
    });

    // As string: a status a newer backend adds still reaches the fallback below.
    switch (run.status as string) {
        case "pending": {
            const offline =
                run.runnerOnline === false || (run.runnerOnline == null && !!run.nextDispatchAt);
            return offline
                ? {
                      ...base,
                      headline: "Waiting for runner",
                      clock: "wait",
                      tone: "warn",
                      icon: Clock,
                      why: "The run starts the moment it connects.",
                      body: "waiting",
                      panelTitle: `${Runner} isn't connected`,
                      stop: CANCEL,
                  }
                : {
                      ...base,
                      headline: "Queued",
                      clock: "wait",
                      tone: "muted",
                      icon: Hourglass,
                      why: `It starts as soon as one opens on ${runner}.`,
                      body: "waiting",
                      panelTitle: "Waiting for a free slot",
                      stop: CANCEL,
                  };
        }
        case "dispatched": {
            const tries = (run.ackAttempts ?? 0) + 1;
            return {
                ...base,
                headline: "Starting",
                clock: "wait",
                tone: "info",
                icon: Send,
                busy: true,
                why:
                    tries > 1
                        ? `It hasn't confirmed it yet, so it was sent again (try ${tries} of ${ACK_TRIES}).`
                        : "Waiting for it to confirm it has started.",
                body: "waiting",
                panelTitle: `Sent to ${runner}`,
                stop: CANCEL,
            };
        }
        case "running":
            return {
                ...base,
                headline: "Running for",
                clock: "run",
                tone: "info",
                icon: LoaderCircle,
                busy: true,
                stop: STOP,
            };
        case "stopping":
            return {
                ...base,
                headline: "Stopping after",
                clock: started ? "run" : null,
                tone: "warn",
                icon: LoaderCircle,
                busy: true,
                why: `Asked ${runner} to stop it, waiting for it to confirm.`,
            };
        case "ok":
            // isFailure decides ok or err, so an ok run may still have exited
            // non-zero (or been killed, or crashed): the task's failure rules
            // forgave it.
            if (run.isFailure === false && ((run.exitCode ?? 0) !== 0 || run.signal || reason))
                return forgiven();
            return {
                ...base,
                headline: "Succeeded in",
                clock: "run",
                tone: "calm",
                icon: CircleCheck,
            };
        case "err":
            switch (reason) {
                case "start-failed":
                    return {
                        ...base,
                        // A service that exits 0 before healthy_after did start; it
                        // just didn't stay up (often a command that daemonizes).
                        headline:
                            ctx.service && run.exitCode === 0
                                ? "Exited too soon"
                                : "Couldn't start",
                        clock: null,
                        tone: "danger",
                        icon: CircleX,
                        why: ctx.service
                            ? run.exitCode === 0
                                ? "It exited before healthy_after, which counts as a failed start. A service must stay in the foreground. The runner restarts it until restart_attempts failed starts in a row."
                                : "It stopped before healthy_after, which counts as a failed start. The runner restarts it until restart_attempts failed starts in a row."
                            : "The runner couldn't start the process.",
                        quote: true,
                        showExit: true,
                    };
                case "dispatch-timeout":
                    return never(
                        "Never started",
                        "danger",
                        Ban,
                        `${Runner} never confirmed it, even after ${(run.ackAttempts ?? 0) + 1} tries.`,
                    );
                case "rejected":
                    return never(
                        "Rejected by runner",
                        "danger",
                        Ban,
                        ctx.detail?.trim()
                            ? `${Runner} said: ${ctx.detail.trim()}`
                            : `${Runner} didn't say why.`,
                    );
            }
            // Rows from before isFailure decided the status.
            if (run.isFailure === false) return forgiven();
            return {
                ...base,
                headline: reason === "crashed" ? "Crashed after" : "Failed after",
                clock: "run",
                tone: "danger",
                icon: CircleX,
                why:
                    reason === "log-overflow"
                        ? "Killed because its output passed the task's log size limit."
                        : reason === "unhealthy"
                          ? "Stopped by its health check."
                          : reason === "crashed"
                            ? (exitWhy() ?? "The process died unexpectedly.")
                            : reason
                              ? getEndReasonText(reason)
                              : (exitWhy() ??
                                (run.exitCode === 0 && run.isFailure
                                    ? "It exited with code 0, but this task's failure rules count it as a failure."
                                    : undefined)),
                quote: true,
                showExit: true,
            };
        case "timeout":
            return {
                ...base,
                headline: "Timed out after",
                clock: "run",
                tone: "danger",
                icon: TimerOff,
                why: ctx.timeoutMs
                    ? `It ran past the task's ${formatDuration(ctx.timeoutMs)} limit and was stopped.`
                    : "It ran past the task's time limit and was stopped.",
                quote: true,
            };
        case "crashed":
            if (reason === "connection-lost")
                return {
                    ...base,
                    headline: "Lost contact after",
                    clock: "run",
                    tone: "warn",
                    icon: Unplug,
                    why: `${Runner} disconnected while this was running. It may still be running there; the real result shows here once ${runner} reconnects.`,
                    stop: {
                        label: "Stop",
                        confirmTitle: "Stop it on the runner?",
                        confirmText: `If it is still running on ${runner}, the runner is told to stop it as soon as it reconnects.`,
                        confirmLabel: "Stop",
                    },
                };
            if (reason === "abandoned" && !started)
                return never(
                    "Gave up waiting",
                    "danger",
                    Ban,
                    `${Runner} ${NEVER_CONNECTED}, so the run was dropped${run.dispatchAttempts ? ` after ${run.dispatchAttempts} tries` : ""}.`,
                );
            if (reason === "timeout")
                return {
                    ...base,
                    headline: "No result after",
                    clock: "run",
                    tone: "danger",
                    icon: TimerOff,
                    why: `${Runner} never reported how it ended, and its time limit passed.`,
                };
            return {
                ...base,
                headline: "Crashed after",
                clock: started ? "run" : null,
                tone: "danger",
                icon: CircleX,
                why: reason ? getEndReasonText(reason) : exitWhy(),
                quote: true,
                showExit: true,
            };
        case "stopped":
            if (!started)
                return never(
                    "Cancelled before it started",
                    "muted",
                    CircleSlash,
                    run.stoppedBy
                        ? `${run.stoppedBy} cancelled it while it was queued.`
                        : (stoppedWhy(reason, runner, Runner) ??
                              "It was cancelled while it was queued."),
                );
            return {
                ...base,
                headline: "Stopped after",
                clock: "run",
                tone: reason === "abandoned" ? "warn" : "muted",
                icon: reason === "abandoned" ? Hand : Square,
                why: stoppedWhy(reason, runner, Runner),
            };
        case "skip":
            return never("Skipped", "muted", CircleSlash, skippedWhy(reason, Runner));
    }
    return {
        ...base,
        headline: getEndReasonText(run.status),
        clock: null,
        tone: "muted",
        icon: CircleSlash,
    };
}

function stoppedWhy(reason: string, runner: string, Runner: string): string | undefined {
    switch (reason) {
        case "":
        case "manual-stop":
            return undefined;
        case "abandoned":
            return `${Runner} never confirmed the stop. If it is still running it, the stop is sent again when it reconnects.`;
        case "concurrency-limit":
            return "Stopped to make room for a newer run of this task.";
        case "daemon-stopped":
            return `${Runner} shut down while this was running.`;
        case "task-disabled":
            return `The task was disabled or removed from ${runner}.`;
        default:
            return getEndReasonText(reason);
    }
}

function skippedWhy(reason: string, Runner: string): string | undefined {
    switch (reason) {
        case "concurrency-limit":
            return "The previous run of this task was still going, and the task skips overlapping runs.";
        case "queue-limit":
            return "The task's queue was already full when this run was due.";
        case "task-disabled":
            return "The task was disabled or removed from its runner before this run could start.";
        case "superseded":
            return "It retried a run that turned out to be still running, so it wasn't needed.";
        case "missed":
            return `${Runner} was down when this run was due.`;
        case "dst-skipped":
            return "Its time came round twice when the clocks went back. Only the first one runs.";
        case "":
            return undefined;
        default:
            return getEndReasonText(reason);
    }
}
