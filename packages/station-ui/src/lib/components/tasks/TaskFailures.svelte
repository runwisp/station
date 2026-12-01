<script lang="ts">
    import { Plus, X } from "@lucide/svelte";
    import { AccordionItem, Button, Checkbox, Input, Radio, RadioGroup } from "@runwisp/ui";
    import Overridable from "./Overridable.svelte";
    import { getTaskOverrides } from "./overrides.js";
    import {
        FAILURE_REASONS,
        invalidCode,
        parseFailures,
        serializeFailures,
        type ExitRule,
    } from "./failures.js";
    import type { TaskKind } from "./types.js";

    let {
        failures = $bindable(),
        kind,
        purpose,
    }: {
        /** null: the built-in default (or the runwisp.toml's); []: nothing fails. */
        failures?: string[] | null;
        kind?: TaskKind;
        /** What the classification drives for this kind, e.g. retries. */
        purpose: string;
    } = $props();

    const overrides = getTaskOverrides();
    const fromToml = $derived(overrides?.toml ?? false);
    const isService = $derived(kind === "service");
    const reasons = $derived(
        FAILURE_REASONS.filter((r) => !r.only || r.only === (isService ? "service" : "task")),
    );

    // Edits write `failures` only from user input (commit), so loading a task
    // never rewrites its list. A `failures` change the form didn't make (a
    // reset to the runwisp.toml value) re-seeds it.
    let custom = $state(failures != null);
    let rules = $state(parseFailures(failures));
    let written = JSON.stringify(failures ?? null);
    let open = $state(failures != null);

    function commit() {
        failures = custom ? serializeFailures(rules) : null;
        written = JSON.stringify(failures);
    }
    $effect(() => {
        const incoming = JSON.stringify(failures ?? null);
        if (incoming === written) return;
        written = incoming;
        custom = failures != null;
        rules = parseFailures(failures);
    });

    function setMode(mode: string) {
        custom = mode === "custom";
        // Start a custom list from what applied until now.
        const toml = overrides?.values.failures;
        if (custom) rules = parseFailures(fromToml && Array.isArray(toml) ? toml : null);
        commit();
    }
    function setReason(reason: string, on: boolean) {
        rules.reasons = on ? [...rules.reasons, reason] : rules.reasons.filter((r) => r !== reason);
        commit();
    }

    const codesError = $derived(
        rules.exit === "codes" && invalidCode(rules.codes)
            ? `"${invalidCode(rules.codes)}" isn't an exit code or range between 1 and 255.`
            : undefined,
    );
    const builtIn = $derived(
        `exits with a non-zero code, times out, crashes, can't start, hits its log limit, or ${isService ? "fails its health check" : "misses its schedule"}`,
    );
</script>

<AccordionItem variant="framed" bind:open>
    {#snippet title()}
        <span class="flex items-center gap-2.5">
            <span class="text-on-surface text-sm font-medium">What counts as a failure</span>
            <span class="text-on-surface-faint text-xs">
                {custom ? "Custom rules" : fromToml ? "runwisp.toml rules" : "Built-in rules"}
            </span>
        </span>
    {/snippet}
    <Overridable field="failures">
        <div class="space-y-6">
            <RadioGroup
                name="failures-mode"
                orientation="horizontal"
                hint={purpose}
                bind:value={() => (custom ? "custom" : "default"), setMode}
            >
                <Radio value="default" label={fromToml ? "Use runwisp.toml" : "Built-in rules"} />
                <Radio value="custom" label="Custom rules" />
            </RadioGroup>

            {#if !custom}
                <p class="text-on-surface-muted text-sm">
                    {#if fromToml}
                        The task's <code>failures</code> list in runwisp.toml decides. Without one,
                        a run fails when it {builtIn}.
                    {:else}
                        A run fails when it {builtIn}.
                    {/if}
                </p>
            {:else}
                <RadioGroup
                    name="failures-exit"
                    label="When the command exits with an error code"
                    bind:value={
                        () => rules.exit,
                        (v: string) => {
                            rules.exit = v as ExitRule;
                            commit();
                        }
                    }
                >
                    <Radio value="any" label="Any non-zero code fails" />
                    <Radio value="codes" label="Only some codes fail" />
                    {#if rules.exit === "codes"}
                        <div class="ml-8 max-w-xs space-y-1.5">
                            <Input
                                placeholder="e.g. 1, 3-5, 42"
                                aria-invalid={codesError ? "true" : undefined}
                                bind:value={
                                    () => rules.codes,
                                    (v: string) => {
                                        rules.codes = v;
                                        commit();
                                    }
                                }
                            />
                            <!-- Not Input's error prop: Input clears that on every keystroke. -->
                            <p
                                class={[
                                    "text-xs",
                                    codesError ? "text-danger-soft-text" : "text-on-surface-muted",
                                ]}
                            >
                                {codesError ??
                                    "Exit codes or ranges, separated by commas. Other codes count as success."}
                            </p>
                        </div>
                    {/if}
                    <Radio
                        value="ignore"
                        label="Exit codes don't matter"
                        description="Only the rules below decide."
                    />
                </RadioGroup>

                <div class="space-y-2">
                    <div class="text-on-surface-muted font-mono text-xs font-medium">
                        When a line of output matches
                    </div>
                    {#each rules.patterns as _, i (i)}
                        <div class="flex gap-2">
                            <Input
                                class="flex-1 font-mono"
                                placeholder="(?i)error|fatal"
                                bind:value={
                                    () => rules.patterns[i],
                                    (v: string) => {
                                        rules.patterns[i] = v;
                                        commit();
                                    }
                                }
                            />
                            <Button
                                variant="ghost"
                                size="sm"
                                aria-label="Remove pattern"
                                onclick={() => {
                                    rules.patterns = rules.patterns.filter((_, j) => j !== i);
                                    commit();
                                }}
                            >
                                {#snippet icon()}<X size={16} />{/snippet}
                            </Button>
                        </div>
                    {/each}
                    <Button
                        variant="secondary"
                        size="sm"
                        onclick={() => (rules.patterns = [...rules.patterns, ""])}
                    >
                        {#snippet icon()}<Plus size={16} />{/snippet}
                        Add pattern
                    </Button>
                    <p class="text-on-surface-muted text-xs">
                        A regular expression (RE2). A match fails the run even if it exits with 0.
                    </p>
                </div>

                <div class="space-y-3">
                    <div class="text-on-surface-muted font-mono text-xs font-medium">
                        Other endings that count as a failure
                    </div>
                    <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                        {#each reasons as r (r.value)}
                            <Checkbox
                                label={r.label}
                                description={r.description}
                                bind:checked={
                                    () => rules.reasons.includes(r.value),
                                    (on: boolean) => setReason(r.value, on)
                                }
                            />
                        {/each}
                    </div>
                </div>
            {/if}
        </div>
    </Overridable>
</AccordionItem>
