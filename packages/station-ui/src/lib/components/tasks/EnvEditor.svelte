<!--
  Environment variables and secrets in one list: NAME | value | lock | trash.
  A locked row is a secret: sent sealed on save and never shown again. The
  rows are env-rows.ts's model; the parent turns them into what a save sends.
-->
<script lang="ts">
    import { untrack } from "svelte";
    import { SvelteSet } from "svelte/reactivity";
    import { Eye, EyeOff, Lock, LockOpen, Plus, Trash } from "@lucide/svelte";
    import { Badge, Button, Input } from "@runwisp/ui";
    import { autoLock, pasteDotenv, type EnvRow } from "./env-rows.js";

    interface Props {
        value?: EnvRow[];
        label?: string;
        readonly?: boolean;
        emptyText?: string;
        /** Several runners: how many of them have each saved secret, by its saved name. */
        secretCoverage?: Record<string, { have: number; of: number }>;
        /** Why the secrets won't reach runs; shown while a row is a secret. */
        blockedReason?: string;
    }

    let {
        value = $bindable([]),
        label,
        readonly = false,
        emptyText = "No variables set.",
        secretCoverage,
        blockedReason,
    }: Props = $props();

    const MASK = "••••••••";
    const FIELD =
        "border-outline hover:border-outline-hover bg-surface-raised text-on-surface placeholder:text-on-surface-faint focus:border-ring focus:ring-ring disabled:bg-surface-sunken disabled:text-on-surface-muted w-full rounded-[3px] border px-3.5 py-2 font-mono text-sm shadow-sm focus:ring-1 focus:outline-none disabled:cursor-not-allowed";
    const SEALED =
        "border-outline bg-surface-sunken text-on-surface-muted flex h-10 min-w-0 items-center gap-2 rounded-[3px] border px-3.5 font-mono text-sm";
    const SQUARE =
        "bevel-neutral text-on-surface-muted inline-flex h-10 w-10 items-center justify-center rounded-[3px] disabled:cursor-not-allowed disabled:opacity-50";

    const revealed = new SvelteSet<EnvRow>();
    // The row whose value field takes focus when it mounts (Replace, or a
    // paste that turned an input into a textarea).
    let focusRow: EnvRow | null = null;

    // A Station row overrides the runwisp.toml secret of the same name.
    const stationNames = $derived(new Set(value.filter((r) => !r.source).map((r) => r.key.trim())));
    const hasSecret = $derived(value.some((r) => r.secret && !r.source));

    const lineCount = (v: string) => v.split("\n").length;

    function focusIfAsked(row: EnvRow) {
        return (el: HTMLInputElement | HTMLTextAreaElement) =>
            untrack(() => {
                if (focusRow !== row) return;
                focusRow = null;
                el.focus();
                el.setSelectionRange(el.value.length, el.value.length);
            });
    }

    function addRow() {
        value = [...value, { key: "", value: "", secret: false }];
    }

    function removeRow(i: number) {
        value = value.filter((_, j) => j !== i);
    }

    function toggleLock(row: EnvRow) {
        row.lockTouched = true;
        revealed.delete(row);
        if (row.secret) {
            // A saved value can't be shown: its row turns into an empty plain field.
            if (row.sealedFrom && !row.replace) row.value = "";
            row.secret = false;
            row.replace = false;
        } else if (row.sealedFrom && row.value === "") {
            row.secret = true; // an unlocked saved secret, back as it was
        } else {
            row.secret = true;
            row.replace = !!row.sealedFrom;
        }
    }

    function replace(row: EnvRow) {
        row.replace = true;
        row.value = "";
        focusRow = row;
    }

    // Back to the saved secret, unchanged.
    function cancel(row: EnvRow) {
        row.secret = true;
        row.replace = false;
        row.value = "";
        revealed.delete(row);
    }

    function setValue(row: EnvRow, v: string) {
        // Deleting the last newline swaps the textarea for an input.
        if (row.value.includes("\n") && !v.includes("\n")) focusRow = row;
        row.value = v;
        autoLock(row);
    }

    // An input drops newlines from a paste; put the text in whole, so the
    // field becomes a textarea.
    function pasteValue(e: ClipboardEvent, row: EnvRow) {
        const el = e.currentTarget;
        const text = e.clipboardData?.getData("text/plain") ?? "";
        if (!(el instanceof HTMLInputElement) || !/[\r\n]/.test(text)) return;
        e.preventDefault();
        const start = el.selectionStart ?? el.value.length;
        const end = el.selectionEnd ?? start;
        focusRow = row;
        setValue(
            row,
            el.value.slice(0, start) + text.replace(/\r\n?/g, "\n") + el.value.slice(end),
        );
    }

    function pasteKey(e: ClipboardEvent, i: number) {
        const next = pasteDotenv(value, i, e.clipboardData?.getData("text/plain") ?? "");
        if (!next) return;
        e.preventDefault();
        value = next;
    }
</script>

<div class="space-y-2">
    {#if label}
        <div class="flex items-center justify-between gap-3">
            <div class="text-on-surface text-sm font-medium">{label}</div>
            <Button variant="secondary" size="sm" onclick={addRow} disabled={readonly} class="!h-8">
                {#snippet icon()}<Plus size={16} />{/snippet}
                Add
            </Button>
        </div>
    {/if}

    {#if value.length === 0}
        <div
            class="border-outline-hover bg-surface text-on-surface-muted rounded-[3px] border border-dashed px-4 py-3 text-sm"
        >
            {emptyText}
        </div>
    {:else}
        <div class="space-y-2">
            {#each value as row, i (i)}
                {@const toml = row.source === "toml"}
                {@const overridden = toml && stationNames.has(row.key)}
                {@const sealed = row.secret && !!row.sealedFrom && !row.replace}
                {@const shown = revealed.has(row)}
                {@const cover = row.sealedFrom ? secretCoverage?.[row.sealedFrom] : undefined}
                {@const canCancel = !readonly && !!row.sealedFrom && !sealed}
                <div
                    class="grid grid-cols-[1fr_1fr_40px_40px] items-start gap-2"
                    class:opacity-60={overridden}
                >
                    {#if toml}
                        <div class={SEALED} class:line-through={overridden}>
                            <span class="truncate">{row.key}</span>
                        </div>
                    {:else}
                        <Input
                            placeholder="NAME"
                            disabled={readonly}
                            value={row.key}
                            oninput={(e) => {
                                row.key = e.currentTarget.value;
                                autoLock(row);
                            }}
                            onpaste={(e) => pasteKey(e, i)}
                        />
                    {/if}

                    {#if toml || sealed || (readonly && row.secret)}
                        <div class={SEALED}>
                            <span class="truncate"
                                >{MASK}{cover && cover.have < cover.of
                                    ? ` · ${cover.have} of ${cover.of} runners`
                                    : ""}</span
                            >
                            {#if toml}
                                <Badge size="sm" class="ml-auto">runwisp.toml</Badge>
                            {:else if !readonly}
                                <Button
                                    variant="ghost"
                                    size="xs"
                                    class="ml-auto"
                                    onclick={() => replace(row)}>Replace</Button
                                >
                            {/if}
                        </div>
                    {:else}
                        <div class="flex min-w-0 items-start gap-2">
                            <div class="relative min-w-0 flex-1">
                                {#if row.value.includes("\n") && row.secret && !shown}
                                    <div class={SEALED}>
                                        <span class="truncate"
                                            >{MASK} · {lineCount(row.value)} lines</span
                                        >
                                    </div>
                                {:else if row.value.includes("\n")}
                                    <textarea
                                        class="{FIELD} resize-y"
                                        class:pr-9={row.secret}
                                        rows={Math.min(lineCount(row.value), 12)}
                                        placeholder="value"
                                        disabled={readonly}
                                        autocomplete="off"
                                        data-1p-ignore
                                        data-lpignore="true"
                                        data-bwignore
                                        value={row.value}
                                        oninput={(e) => setValue(row, e.currentTarget.value)}
                                        onkeydown={(e) => {
                                            if (e.key === "Escape" && canCancel) cancel(row);
                                        }}
                                        {@attach focusIfAsked(row)}></textarea>
                                {:else}
                                    <input
                                        class={FIELD}
                                        class:pr-9={row.secret}
                                        type={row.secret && !shown ? "password" : "text"}
                                        placeholder="value"
                                        disabled={readonly}
                                        autocomplete="off"
                                        data-1p-ignore
                                        data-lpignore="true"
                                        data-bwignore
                                        value={row.value}
                                        oninput={(e) => setValue(row, e.currentTarget.value)}
                                        onpaste={(e) => pasteValue(e, row)}
                                        onkeydown={(e) => {
                                            if (e.key === "Escape" && canCancel) cancel(row);
                                        }}
                                        {@attach focusIfAsked(row)}
                                    />
                                {/if}
                                {#if row.secret}
                                    <button
                                        type="button"
                                        class="text-on-surface-faint hover:text-on-surface absolute top-2.5 right-2.5"
                                        aria-pressed={shown}
                                        aria-label="Show value"
                                        title="Show value"
                                        onclick={() =>
                                            shown ? revealed.delete(row) : revealed.add(row)}
                                    >
                                        {#if shown}<EyeOff size={16} />{:else}<Eye size={16} />{/if}
                                    </button>
                                {/if}
                            </div>
                            {#if canCancel}
                                <Button
                                    variant="ghost"
                                    size="xs"
                                    class="mt-2"
                                    onclick={() => cancel(row)}>Cancel</Button
                                >
                            {/if}
                        </div>
                    {/if}

                    <button
                        type="button"
                        class="{SQUARE} {row.secret ? 'text-primary bevel-primary' : ''}"
                        aria-pressed={row.secret}
                        aria-label="Secret"
                        title="Secret"
                        disabled={readonly || toml}
                        onclick={() => toggleLock(row)}
                    >
                        {#if row.secret}<Lock size={16} />{:else}<LockOpen size={16} />{/if}
                    </button>

                    {#if readonly || toml}
                        <div></div>
                    {:else}
                        <button
                            type="button"
                            class="{SQUARE} hover:bevel-danger-soft-text hover:text-danger-soft-text"
                            title="Remove"
                            aria-label="Remove"
                            onclick={() => removeRow(i)}
                        >
                            <Trash size={16} />
                        </button>
                    {/if}
                </div>
            {/each}
        </div>
    {/if}

    {#if blockedReason && hasSecret}
        <p class="text-danger-soft-text text-sm">{blockedReason}</p>
    {/if}
</div>
