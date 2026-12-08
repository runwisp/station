<script lang="ts">
    import { Circle, CircleCheck, CircleX, Server, WifiOff, ArrowRight } from "@lucide/svelte";

    import type { Snippet } from "svelte";
    import { TaskRef, getEndReasonText } from "@runwisp/station-ui";
    import { plural } from "@runwisp/station-common";

    import type { FailureRow, RunnerRow } from "#lib/api/overview.js";

    let {
        offlineRunners,
        failures,
        relShort,
        needsSetup,
        setupSteps,
    }: {
        offlineRunners: RunnerRow[];
        failures: FailureRow[];
        /** Terse relative time; reads the page clock so it ticks. exact: seconds, never "just now". */
        relShort: (date: Date, exact?: boolean) => string;
        /** First-run checklist, shown instead of triage until the org has a runner and a task. */
        needsSetup: boolean;
        setupSteps: { label: string; detail: string; done: boolean; href: string }[];
    } = $props();

    const nextStep = $derived(setupSteps.find((s) => !s.done));
    // Down runners fold into one row: the Runners card below lists them each.
    const offline = $derived(offlineRunners.filter((r) => r.lastSeen));
    const fresh = $derived(offlineRunners.filter((r) => !r.lastSeen));
    const count = $derived((offlineRunners.length ? 1 : 0) + failures.length);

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
              ? getEndReasonText(f.reason)
              : "failed";
        return f.count > 1 ? `${f.count} failures · last ${head}` : head;
    }
</script>

<!-- What needs the operator, in priority order: the first-run checklist for a
     new org, otherwise offline runners (work blocked) then recent failures.
     Renders nothing when there is nothing to act on. -->
{#if needsSetup}
    <div class="lift relative rounded-[3px]">
        <section class="overflow-hidden rounded-[3px] bg-surface-raised shadow-card">
            <h2 class="border-b border-outline-faint px-4 py-3 text-sm text-on-surface">
                Get started
            </h2>
            <ol class="divide-y divide-outline-faint">
                {#each setupSteps as step, i (step.label)}
                    <li>
                        <a
                            href={step.href}
                            class="group flex items-center gap-3 px-4 py-3 hover:bevel-neutral"
                        >
                            {#if step.done}
                                <CircleCheck size={18} class="shrink-0 text-success-surface" />
                            {:else}
                                <Circle size={18} class="shrink-0 text-on-surface-faint" />
                            {/if}
                            <div class="min-w-0 flex-1">
                                <p
                                    class="text-sm font-medium {step.done
                                        ? 'text-on-surface-muted line-through'
                                        : 'text-on-surface'}"
                                >
                                    {i + 1}. {step.label}
                                </p>
                                {#if !step.done}
                                    <p class="text-xs text-on-surface-muted">{step.detail}</p>
                                {/if}
                            </div>
                            {#if step === nextStep}
                                <ArrowRight
                                    size={16}
                                    class="shrink-0 text-primary transition-transform group-hover:translate-x-0.5"
                                />
                            {/if}
                        </a>
                    </li>
                {/each}
            </ol>
        </section>
    </div>
{:else if count > 0}
    <div class="lift relative rounded-[3px]">
        <section class="overflow-hidden rounded-[3px] bg-surface-raised shadow-card">
            <h2
                class="flex items-center gap-2 border-b border-outline-faint px-4 py-3 text-sm text-on-surface"
            >
                Needs attention
                <span
                    class="rounded-[3px] px-1.5 font-mono text-xs text-danger-soft-text tabular-nums bevel-danger-soft-text"
                    >{count}</span
                >
            </h2>
            <ul class="divide-y divide-outline-faint">
                {#if offlineRunners.length === 1}
                    {@const r = offlineRunners[0]}
                    <!-- Same words and colours as the runners list: Offline is red, a
                     runner that never connected is a neutral setup step. -->
                    {@render item(
                        r.lastSeen ? "crit" : "setup",
                        `/runners/${r.id}`,
                        r.lastSeen ? `${r.id} is offline` : `${r.id} is not connected yet`,
                        r.queued > 0
                            ? `${r.queued} queued ${r.queued === 1 ? "run" : "runs"} waiting`
                            : `${plural(r.taskCount, "task")} assigned`,
                        r.lastSeen ? `last seen ${relShort(r.lastSeen, true)}` : "",
                    )}
                {:else if offlineRunners.length > 1}
                    {@render item(
                        offline.length ? "crit" : "setup",
                        "/runners",
                        runnersTitle,
                        runnersDetail,
                        "",
                    )}
                {/if}
                {#each failures as f (f.id)}
                    {#snippet title()}
                        <TaskRef runnerId={f.runnerId} name={f.name} />
                        <span class="shrink-0"
                            >{f.count > 1 ? "keeps failing" : `${f.number} failed`}</span
                        >
                    {/snippet}
                    {@render item(
                        "warn",
                        `/tasks/${f.taskId}/runs/${f.id}`,
                        title,
                        failureCause(f),
                        relShort(f.at),
                    )}
                {/each}
            </ul>
        </section>
    </div>
{/if}

{#snippet item(
    tone: "crit" | "warn" | "setup",
    href: string,
    title: string | Snippet,
    detail: string,
    when: string,
)}
    <li>
        <a {href} class="group flex items-center gap-3 px-4 py-2.5 hover:bevel-neutral">
            <span
                class="grid h-7 w-7 shrink-0 place-items-center rounded-[3px] {tone === 'crit'
                    ? 'text-danger-soft-text bevel-danger-soft-text'
                    : tone === 'setup'
                      ? 'text-on-surface-muted bevel-neutral'
                      : 'text-warning-soft-text bevel-warning-soft-text'}"
                aria-hidden="true"
            >
                {#if tone === "crit"}<WifiOff size={14} />{:else if tone === "setup"}<Server
                        size={14}
                    />{:else}<CircleX size={14} />{/if}
            </span>
            <div class="min-w-0 flex-1">
                <p class="flex min-w-0 gap-1.5 text-sm font-medium text-on-surface">
                    {#if typeof title === "string"}
                        <span class="truncate" {title}>{title}</span>
                    {:else}
                        {@render title()}
                    {/if}
                </p>
                <p class="truncate font-mono text-xs text-on-surface-muted" title={detail}>
                    {detail}
                </p>
            </div>
            <span class="shrink-0 text-xs text-on-surface-faint">{when}</span>
            <ArrowRight
                size={14}
                class="shrink-0 text-on-surface-faint transition-transform group-hover:translate-x-0.5 group-hover:text-on-surface"
            />
        </a>
    </li>
{/snippet}
