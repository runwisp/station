import { formatRelativeTime, TickingNow } from "@runwisp/ui";
import { Activity, CalendarClock, Clock } from "@lucide/svelte";
import { latestCopyRun, nextScheduledRun, soonestCopyRun, zonedClock } from "./next-run.js";
import { runHealthLine, type RunHealth } from "../../utils/run-health.js";
import type { Task, TaskCopy, TaskSchedule } from "./types.js";

/**
 * The task page's run stats (last run, next run, health) for the Runs tab,
 * and the empty Runs tab's hint. Call during component init: it ticks a
 * clock so the times move without a refetch.
 */
export function taskRunStats(o: {
    task: () => Task;
    schedules: () => TaskSchedule[];
    /** Several runners picked: each one's copy, else null. */
    copies: () => TaskCopy[] | null;
    health: () => RunHealth | null;
    runnerOffline: () => boolean;
}) {
    const clock = new TickingNow(1000);
    $effect(() => clock.start());

    const isService = $derived(o.task().kind === "service");

    // "Last run": when the task's newest run started, or was created when it
    // never started (the route fills lastRunAt), so it dates the run the
    // status comes from.
    const lastRunAt = $derived.by(() => {
        const copies = o.copies();
        return copies ? latestCopyRun(copies) : o.task().lastRunAt;
    });
    const lastRunText = $derived(lastRunAt ? formatRelativeTime(lastRunAt, clock.now) : "");

    // Next scheduled fire. One runner: its schedules as edited; several: the
    // soonest saved one.
    const nextRun = $derived.by(() => {
        const copies = o.copies();
        const task = o.task();
        if (copies) return soonestCopyRun(copies);
        return task.enabled ? nextScheduledRun(o.schedules(), task) : null;
    });
    const nextRunText = $derived(nextRun ? formatRelativeTime(nextRun.at, clock.now) : "");
    // In the viewer's zone like every other time; the schedule's own zone on hover.
    const nextRunClock = $derived(nextRun ? zonedClock(nextRun.at) : "");
    const nextRunZoneClock = $derived.by(() => {
        const zoned = nextRun?.zone ? zonedClock(nextRun.at, nextRun.zone) : "";
        return zoned === nextRunClock ? "" : zoned;
    });

    const items = $derived.by(() => {
        if (isService) return [];
        const health = runHealthLine(o.health(), clock.now, lastRunAt);
        return [
            ...(lastRunText ? [{ label: `Last run ${lastRunText}`, icon: Clock }] : []),
            // An offline runner's schedule doesn't fire: it waits, as the tasks list says.
            ...(nextRunText
                ? [
                      o.runnerOffline()
                          ? {
                                label: `Next run waits for ${o.task().runnerId}`,
                                icon: CalendarClock,
                            }
                          : {
                                label: `Next run ${nextRunText} (${nextRunClock})`,
                                icon: CalendarClock,
                                title: nextRunZoneClock
                                    ? `${nextRunZoneClock} in the schedule's time zone`
                                    : undefined,
                            },
                  ]
                : []),
            ...(health ? [{ label: health, icon: Activity }] : []),
        ];
    });

    const emptyHint = $derived(
        isService
            ? "Each start of an instance shows up here as a run."
            : nextRunText && !o.runnerOffline()
              ? `The next run is ${nextRunText} (${nextRunClock}), or press Run now above.`
              : "Press Run now above to start one.",
    );

    return {
        get items() {
            return items;
        },
        get emptyHint() {
            return emptyHint;
        },
    };
}
