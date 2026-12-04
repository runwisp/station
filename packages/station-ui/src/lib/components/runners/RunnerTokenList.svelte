<!--
  Access-token lifecycle for a runner. Renders as a compact "Manage access
  tokens (N)" trigger so the token table doesn't pollute the Overview; the full
  list + create + revoke flow lives inside a modal. Creation is folded into the
  same modal (a view swap) rather than a second stacked modal.
-->

<script lang="ts">
    import { Trash, Plus, Key, TriangleAlert as AlertTriangle, Calendar } from "@lucide/svelte";
    import { Button, Modal, Select, Alert, DataGrid, AlertDialog } from "@runwisp/ui";
    import type { RunnerToken } from "./types.js";
    import TokenField from "./TokenField.svelte";
    import { TOKEN_EXPIRY_DAYS } from "./presence.js";

    interface Props {
        tokens: RunnerToken[];
        onCreate: (expiresInDays: number) => Promise<string>;
        onRevoke: (hash: string) => Promise<void>;
    }

    let { tokens, onCreate, onRevoke }: Props = $props();

    // "list" is the token table; "config"/"result" are the fold-in create flow.
    type View = "list" | "config" | "result";
    let isManageOpen = $state(false);
    let view = $state<View>("list");
    let createExpiration = $state("1y");
    let createdToken = $state("");
    let isCreating = $state(false);

    // An expired token can't connect anything, so it isn't counted.
    function expired(t: RunnerToken): boolean {
        return !!t.expiresAt && new Date(t.expiresAt).getTime() <= Date.now();
    }
    const activeCount = $derived(tokens.filter((t) => !expired(t)).length);

    // -- Revoke Flow State --
    let revokeTarget = $state<RunnerToken | null>(null);

    function openManage() {
        view = "list";
        isManageOpen = true;
    }

    function closeManage() {
        isManageOpen = false;
        setTimeout(() => {
            view = "list";
            createdToken = "";
            createExpiration = "1y";
        }, 300);
    }

    async function handleCreateSubmit() {
        isCreating = true;
        try {
            createdToken = await onCreate(TOKEN_EXPIRY_DAYS[createExpiration]);
            view = "result";
        } catch {
            // The host reported it; stay on the config step.
        } finally {
            isCreating = false;
        }
    }

    async function handleRevokeConfirm() {
        if (!revokeTarget) return;
        await onRevoke(revokeTarget.hash);
        revokeTarget = null;
    }
</script>

<Button variant="secondary" size="sm" onclick={openManage}>
    {#snippet icon()}<Key size={16} />{/snippet}
    Manage access tokens ({activeCount})
</Button>

{#snippet hintCell(token: RunnerToken)}
    <div class="text-on-surface flex items-center gap-2 font-mono">
        <Key size={14} class="text-on-surface-faint shrink-0" />
        <span>{token.hint}</span>
    </div>
{/snippet}

{#snippet createdCell(token: RunnerToken)}
    {new Date(token.createdAt).toLocaleDateString()}
    {#if token.createdByName}
        <div class="text-on-surface-faint truncate text-xs">by {token.createdByName}</div>
    {/if}
{/snippet}

{#snippet lastUsedCell(token: RunnerToken)}
    {#if token.lastUsedAt}
        <span class="text-on-surface">{new Date(token.lastUsedAt).toLocaleDateString()}</span>
    {:else}
        <span class="text-on-surface-faint italic">Never</span>
    {/if}
{/snippet}

{#snippet expiresCell(token: RunnerToken)}
    {#if token.expiresAt && expired(token)}
        <span class="text-danger-soft-text font-medium">
            Expired {new Date(token.expiresAt).toLocaleDateString()}
        </span>
    {:else if token.expiresAt}
        {new Date(token.expiresAt).toLocaleDateString()}
    {:else}
        <span class="text-on-surface-faint">Never</span>
    {/if}
{/snippet}

{#snippet revokeAction(token: RunnerToken)}
    <button
        class="text-on-surface-faint hover:bevel-danger-soft-text hover:text-danger-soft-text rounded-[3px] p-1.5"
        title="Revoke token"
        onclick={() => (revokeTarget = token)}
    >
        <Trash size={16} />
    </button>
{/snippet}

{#snippet footer()}
    {#if view === "list"}
        <div class="flex w-full justify-between">
            <Button variant="secondary" onclick={() => (view = "config")}>
                {#snippet icon()}<Plus size={16} />{/snippet}
                Generate token
            </Button>
            <Button variant="primary" onclick={closeManage}>Done</Button>
        </div>
    {:else if view === "config"}
        <div class="flex w-full justify-end gap-3">
            <Button variant="ghost" onclick={() => (view = "list")}>Back</Button>
            <Button variant="primary" loading={isCreating} onclick={handleCreateSubmit}>
                Generate token
            </Button>
        </div>
    {:else}
        <div class="flex w-full justify-end">
            <Button
                variant="primary"
                onclick={() => {
                    createdToken = "";
                    view = "list";
                }}>Back to tokens</Button
            >
        </div>
    {/if}
{/snippet}

<Modal
    bind:open={isManageOpen}
    title="Access tokens"
    size="lg"
    closable={view !== "result"}
    onClose={closeManage}
    {footer}
>
    {#if view === "list"}
        <div class="space-y-3">
            <p class="text-on-surface-muted text-sm">Tokens this runner uses to authenticate.</p>
            {#if tokens.length === 0}
                <div
                    class="border-outline flex flex-col items-center justify-center rounded-[3px] border px-4 py-12 text-center"
                >
                    <div
                        class="bg-surface text-on-surface-faint ring-outline mb-4 flex h-12 w-12 items-center justify-center rounded-full ring-1"
                    >
                        <Key size={24} />
                    </div>
                    <h4 class="text-on-surface font-medium">No active tokens</h4>
                    <p class="text-on-surface-muted mt-1 max-w-xs text-sm">
                        This runner cannot connect until you generate a token.
                    </p>
                    <Button
                        variant="secondary"
                        size="sm"
                        class="mt-4"
                        onclick={() => (view = "config")}
                    >
                        Generate your first token
                    </Button>
                </div>
            {:else}
                <DataGrid
                    emptyMessage="No tokens. Create one to connect a daemon."
                    columns={[
                        { key: "hint", label: "Token hint", width: "220px", render: hintCell },
                        { key: "createdAt", label: "Created", width: "130px", render: createdCell },
                        {
                            key: "lastUsedAt",
                            label: "Last used",
                            width: "130px",
                            render: lastUsedCell,
                        },
                        { key: "expiresAt", label: "Expires", render: expiresCell },
                    ]}
                    data={tokens}
                    rowKey="hash"
                    compact
                >
                    {#snippet rowAction(token)}
                        {@render revokeAction(token)}
                    {/snippet}
                </DataGrid>
            {/if}
        </div>
    {:else if view === "config"}
        <div class="space-y-4">
            <p class="text-on-surface-muted text-sm">
                This token will allow a daemon to connect as this runner. Treat it like a password.
            </p>

            <div class="space-y-1.5">
                <Select
                    label="Expiration"
                    bind:value={createExpiration}
                    options={[
                        { value: "30d", label: "30 days", icon: Calendar },
                        { value: "90d", label: "90 days", icon: Calendar },
                        { value: "1y", label: "1 year", icon: Calendar },
                        { value: "2y", label: "2 years", icon: Calendar },
                    ]}
                />
            </div>
        </div>
    {:else}
        <div class="space-y-6">
            <Alert variant="success" title="Token created" />

            <div class="space-y-2">
                <p class="text-on-surface text-sm font-medium">
                    Copy your token now. You won't be able to see it again.
                </p>
                <TokenField token={createdToken} />
            </div>
        </div>
    {/if}
</Modal>

<!-- Revoke Confirmation (stacks over the manage modal) -->
<AlertDialog
    open={!!revokeTarget}
    title="Revoke token?"
    confirmLabel="Revoke token"
    confirmVariant="danger"
    onConfirm={handleRevokeConfirm}
    onCancel={() => (revokeTarget = null)}
>
    <div class="text-on-surface-muted space-y-3">
        <p>
            Are you sure you want to revoke the token
            <span class="bg-surface-sunken text-on-surface rounded-[3px] px-1 font-mono font-medium"
                >{revokeTarget?.hint}</span
            >?
        </p>
        <div
            class="text-danger-soft-text bevel-danger-soft-text flex items-start gap-3 rounded-[3px] border border-transparent p-3 text-sm"
        >
            <AlertTriangle size={18} class="mt-0.5 shrink-0" />
            <p>Any daemon currently using this token will be disconnected immediately.</p>
        </div>
    </div>
</AlertDialog>
