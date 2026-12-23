<script lang="ts">
    import { CircleCheck, ArrowRight } from "@lucide/svelte";
    import { Badge, Card, Heading } from "@runwisp/ui";

    import type { Snippet } from "svelte";
    import { TaskRef, getEndReasonText } from "@runwisp/station-ui";
    import { nameList, plural } from "@runwisp/station-common";

    import { formatAge, formatRelativeCompact } from "@runwisp/ui/utils/format.js";
    import type { RunnerRow } from "#lib/api/overview.js";
    import { foldByRunner, type CrashingService, type FailureRow } from "./triage.js";
    import type { CheckInAlert } from "#lib/checkins/checkins.js";

    let {
        offlineRunners,
        crashing,
        failures,
        checkInAlerts = [],
        now,
        needsSetup,
        setupSteps,
    }: {
        offlineRunners: RunnerRow[];
        /** Services that keep crashing. */
        crashing: CrashingService[];
        failures: FailureRow[];
        /** Down machines, then failed and missed check-ins. */
        checkInAlerts?: CheckInAlert[];
        /** The page clock, so relative times tick. */
        now: Date;
        /** First-run checklist, shown until the org has a runner and a task. */
        needsSetup: boolean;
        setupSteps: { label: string; done: boolean; href: string }[];
    } = $props();

    const nextStep = $derived(setupSteps.find((s) => !s.done));
    // Down runners fold into one row: the Runners card below lists them each.
    const offline = $derived(offlineRunners.filter((r) => r.lastSeen));
    const fresh = $derived(offlineRunners.filter((r) => !r.lastSeen));
    const count = $derived(
        offlineRunners.length + crashing.length + failures.length + checkInAlerts.length,
    );

    const trouble = $derived(foldByRunner(crashing, failures));

    const runnersTitle = $derived(
        [
            offline.length && `${plural(offline.length, "runner")} offline`,
            fresh.length &&
                `${offline.length ? fresh.length : plural(fresh.length, "runner")} not connected yet`,
        ]
            .filter(Boolean)
            .join(", "),
    );
    const runnersDetail = $derived.by(() => {
        const names = offlineRunners.slice(0, 3).map((r) => r.id);
        const more = offlineRunners.length - names.length;
        const queued = offlineRunners.reduce((n, r) => n + r.queued, 0);
        return [
            names.join(", ") + (more > 0 ? ` +${more} more` : ""),
            queued > 0 && `${queued} queued ${queued === 1 ? "run" : "runs"} waiting`,
        ]
            .filter(Boolean)
            .join(" · ");
    });

    // One-line cause: the newest failure's exit code (else the terminal
    // reason), led by how many there were when it repeats.
    function failureCause(f: FailureRow): string {
        // A clean exit says nothing about why it failed; the end reason does.
        const head = f.exitCode
            ? `exit ${f.exitCode}`
            : f.reason
              ? getEndReasonText(f.reason, null, f.neverStarted)
              : "failed";
        return f.count > 1 ? `${f.count} failures · ${head}` : head;
    }
</script>

<!-- What needs the operator, in priority order: offline runners (work blocked),
     runners with several tasks failing, crashing services, recent failures,
     check-ins, then the first-run checklist for a new org (it may use check-ins
     before it has a runner).
     Renders nothing when there is nothing to act on. Entries are bevel keys,
     as on the daemon overview: an alarm carries the danger tint, a runner that
     never connected the warning tint; state lives in the entry, never a
     coloured edge. The page puts the checklist full width and the triage keys
     at the top of its right column. -->
{#if count > 0}
    <!-- No card around it: the tinted keys carry the alarm themselves. -->
    <section>
        <h2 class="sr-only">Needs attention</h2>
        <!-- One column: beside Recent runs on a wide screen, full width below. -->
        <ul class="grid gap-2">
            {#if offlineRunners.length === 1}
                {@const r = offlineRunners[0]}
                <!-- Same words as the runners list: Offline is red, a runner that
                     never connected is a yellow setup step. -->
                <!-- Waiting runs open filtered, where they can be cancelled. -->
                {@render item(
                    r.lastSeen ? "crit" : "warn",
                    r.queued > 0 ? `/runners/${r.id}?tab=runs&status=pending` : `/runners/${r.id}`,
                    r.lastSeen ? `${r.id} is offline` : `${r.id} is not connected yet`,
                    r.queued > 0
                        ? `${r.queued} queued ${r.queued === 1 ? "run" : "runs"} waiting`
                        : `${plural(r.taskCount, "task")} assigned`,
                    r.lastSeen ? `last seen ${formatRelativeCompact(r.lastSeen, now)} ago` : "",
                )}
            {:else if offlineRunners.length > 1}
                {@render item(
                    offline.length ? "crit" : "warn",
                    "/runners",
                    runnersTitle,
                    runnersDetail,
                    "",
                )}
            {/if}
            {#each trouble.runners.slice(0, 4) as r (r.runnerId)}
                {@render item(
                    "crit",
                    r.href,
                    `${plural(r.names.length, "task")} failing on ${r.runnerId}`,
                    nameList(r.names),
                    "",
                )}
            {/each}
            <!-- The Services card names every one. -->
            {#each trouble.crashing.slice(0, 4) as s (s.taskId)}
                {#snippet title()}
                    <TaskRef runnerId={s.runnerId} name={s.name} />
                    <span class="shrink-0">{s.label.toLowerCase()}</span>
                {/snippet}
                {@render item("crit", `/tasks/${s.taskId}`, title, s.detail, "")}
            {/each}
            {#each trouble.failures.slice(0, 4) as f (f.id)}
                {#snippet title()}
                    <TaskRef runnerId={f.runnerId} name={f.name} />
                    <!-- The runs list's word for the run: "#12 crashed". -->
                    <span class="shrink-0" title={f.statusDescription}
                        >{f.count > 1
                            ? "keeps failing"
                            : `${f.number} ${f.statusLabel.toLowerCase()}`}</span
                    >
                {/snippet}
                {@render item(
                    "crit",
                    `/tasks/${f.taskId}/runs/${f.id}`,
                    title,
                    failureCause(f),
                    formatAge(f.at, now),
                )}
            {/each}
            {#each checkInAlerts as a (a.href)}
                {@render item("crit", a.href, a.title, a.detail, a.at ? formatAge(a.at, now) : "")}
            {/each}
        </ul>
    </section>
{/if}
{#if needsSetup}
    <div class="lift relative rounded-[3px]">
        <Card padding="none" bodyClass="px-4 pt-6 pb-4 md:px-6">
            <div class="flex items-center justify-between gap-3">
                <Heading level={2} size="sm">Get started</Heading>
                <Badge variant="primary"
                    >{setupSteps.filter((s) => s.done).length}/{setupSteps.length}</Badge
                >
            </div>
            <ol class="mt-4 grid gap-2 md:grid-cols-3">
                {#each setupSteps as step, i (step.label)}
                    <li>
                        <a
                            href={step.href}
                            class="group flex h-full items-start gap-3 rounded-[3px] p-3 {step ===
                            nextStep
                                ? 'bevel-primary'
                                : 'bevel-neutral hover:bevel-primary'}"
                        >
                            {#if step.done}
                                <CircleCheck size={16} class="mt-0.5 shrink-0 text-success" />
                            {:else}
                                <span
                                    class="mt-px w-4 shrink-0 text-center font-mono text-sm text-on-surface-faint tabular-nums"
                                    >{i + 1}</span
                                >
                            {/if}
                            <div class="min-w-0 flex-1">
                                <p
                                    class="text-sm font-medium {step.done
                                        ? 'text-on-surface-muted line-through'
                                        : step === nextStep
                                          ? 'text-primary'
                                          : 'text-on-surface'}"
                                >
                                    {step.label}
                                </p>
                            </div>
                            {#if step === nextStep}
                                <ArrowRight size={14} class="mt-0.5 shrink-0 text-primary" />
                            {/if}
                        </a>
                    </li>
                {/each}
            </ol>
        </Card>
    </div>
{/if}

{#snippet item(
    tone: "crit" | "warn",
    href: string,
    title: string | Snippet,
    detail: string,
    when: string,
)}
    <li class="min-w-0">
        <a
            {href}
            class="group flex h-full items-start gap-3 rounded-[3px] p-3 {tone === 'crit'
                ? 'bevel-danger-soft-text hover:bevel-danger-surface'
                : 'bevel-warning-soft-text hover:bevel-warning-surface'}"
        >
            <div class="min-w-0 flex-1">
                <p class="flex min-w-0 gap-1.5 text-sm font-medium text-on-surface">
                    {#if typeof title === "string"}
                        <span class="truncate" {title}>{title}</span>
                    {:else}
                        {@render title()}
                    {/if}
                </p>
                <!-- Two lines before it cuts: one cut a reason mid-word. -->
                <p
                    class="mt-0.5 line-clamp-2 font-mono text-xs {tone === 'crit'
                        ? 'text-danger-soft-text'
                        : 'text-warning-soft-text'}"
                    title={detail}
                >
                    {detail}{#if when}<span class="text-on-surface-faint">{` · ${when}`}</span>{/if}
                </p>
            </div>
            <ArrowRight
                size={14}
                class="mt-0.5 shrink-0 text-on-surface-faint group-hover:text-on-surface"
            />
        </a>
    </li>
{/snippet}
