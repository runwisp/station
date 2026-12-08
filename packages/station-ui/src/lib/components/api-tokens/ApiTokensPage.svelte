<!--
  Org API tokens: list, create (name + expiry + permission preset), revoke.
  Creation is a view swap inside one modal; the plaintext token is shown once
  together with a ready-to-run curl that dispatches a run.
-->

<script lang="ts">
    import PageTitle from "../PageTitle.svelte";
    import { savedPageSize } from "../../utils/page-size.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import { Check, Copy, Key, Plus, Trash, TriangleAlert } from "@lucide/svelte";
    import {
        Alert,
        AlertDialog,
        Badge,
        Button,
        Checkbox,
        CodeBlock,
        CopyFeedback,
        DataGrid,
        EmptyState,
        Input,
        Link,
        Modal,
        PageContainer,
        Select,
    } from "@runwisp/ui";
    import { formatDateTime } from "@runwisp/ui/utils/format.js";
    import {
        alreadyReported,
        can,
        permissionLabel,
        SYSTEM_PERMISSIONS,
        taskRef,
    } from "@runwisp/station-common";
    import type { ApiToken, ApiTokenInput } from "./types.js";
    import { requiresPermission } from "../members/utils.js";
    import CursorPager, { pagerVisible } from "../crud/CursorPager.svelte";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";

    interface Props {
        /** One page of the org's tokens, newest first. */
        tokens: ApiToken[];
        /** Where the host stands in the paged list; it loads the page on screen. */
        pages: CursorPages;
        pageSize?: number;
        orgId: string;
        /** Permissions of the signed-in user; a token can only get a subset. */
        userPermissions: string[];
        /** Creates the token and resolves to its plaintext (shown once). */
        onCreate: (input: ApiTokenInput) => Promise<string>;
        onRevoke: (id: string) => Promise<void>;
        /** Public origin used in the curl example. Defaults to the current origin. */
        baseUrl?: string;
        /** Dispatchable tasks offered to fill the curl example's runner and task ids. */
        tasks?: { id: string; name: string; runnerId: string }[];
    }

    let {
        tokens,
        pages,
        pageSize = $bindable(savedPageSize()),
        orgId,
        userPermissions,
        onCreate,
        onRevoke,
        baseUrl,
        tasks = [],
    }: Props = $props();

    const canManage = $derived(can(userPermissions, "org.manage.tokens"));
    const origin = $derived(baseUrl ?? window.location.origin);

    // Only offer permissions the user holds; the server rejects anything else.
    const grantable = $derived(SYSTEM_PERMISSIONS.filter((p) => can(userPermissions, p.id)));
    const PRESETS = {
        trigger: {
            label: "Trigger runs",
            perms: ["tasks.read", "tasks.run.start", "tasks.run.inputs"],
        },
        read: {
            label: "Read-only",
            perms: SYSTEM_PERMISSIONS.filter((p) => p.id.endsWith(".read")).map((p) => p.id),
        },
    } as const;
    const EXPIRY_DAYS: Record<string, number> = { "30d": 30, "90d": 90, "1y": 365, never: 0 };

    type View = "form" | "result";
    let createOpen = $state(false);
    let view = $state<View>("form");
    let name = $state("");
    let expiry = $state("90d");
    let preset = $state<"trigger" | "read" | "custom">("trigger");
    let custom = $state<string[]>([]);
    let creating = $state(false);
    let createdToken = $state("");
    let formError = $state("");
    let revokeTarget = $state<ApiToken | null>(null);
    let sampleTaskId = $state("");
    const tokenCopy = new CopyFeedback();

    const chosen = $derived(
        (preset === "custom" ? custom : [...PRESETS[preset].perms]).filter((p) =>
            can(userPermissions, p),
        ),
    );

    function openCreate() {
        view = "form";
        name = "";
        expiry = "90d";
        preset = "trigger";
        custom = [];
        formError = "";
        createdToken = "";
        sampleTaskId = "";
        createOpen = true;
    }

    async function submit() {
        if (!name.trim()) {
            formError = "Give the token a name.";
            return;
        }
        if (chosen.length === 0) {
            formError = "Pick at least one permission you hold.";
            return;
        }
        creating = true;
        formError = "";
        try {
            createdToken = await onCreate({
                name: name.trim(),
                permissions: chosen,
                expiresInDays: EXPIRY_DAYS[expiry],
            });
            view = "result";
        } catch (err) {
            formError = err instanceof Error ? err.message : "Failed to create token.";
        } finally {
            creating = false;
        }
    }

    function toggleCustom(id: string, on: boolean) {
        custom = on ? [...custom, id] : custom.filter((p) => p !== id);
    }

    const sampleTask = $derived(tasks.find((t) => t.id === sampleTaskId));
    const curl = $derived(
        [
            "curl -X POST \\",
            `  -H "Authorization: Bearer ${createdToken}" \\`,
            `  -H "Content-Type: application/json" -d '{}' \\`,
            `  ${origin}/api/v1/orgs/${orgId}/runners/${sampleTask?.runnerId ?? "<runnerId>"}/tasks/${sampleTask?.id ?? "<taskId>"}/dispatch`,
        ].join("\n"),
    );

    async function confirmRevoke() {
        if (!revokeTarget) return;
        const target = revokeTarget;
        revokeTarget = null;
        try {
            await onRevoke(target.id);
            toast.success(`Revoked ${target.name}`);
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Failed to revoke the token"));
        }
    }
</script>

{#snippet nameCell(t: ApiToken)}
    <div class="flex items-center gap-2">
        <Key size={14} class="text-on-surface-faint shrink-0" />
        <div class="min-w-0">
            <div class="text-on-surface truncate font-medium">{t.name}</div>
            <div class="text-on-surface-muted font-mono text-xs">rwapi_{t.hint}</div>
        </div>
    </div>
{/snippet}

{#snippet permsCell(t: ApiToken)}
    <div class="flex flex-wrap gap-1">
        {#each t.permissions.slice(0, 3) as p (p)}
            <Badge variant="default" size="sm">{permissionLabel(p)}</Badge>
        {/each}
        {#if t.permissions.length > 3}
            <Badge variant="default" size="sm">+{t.permissions.length - 3}</Badge>
        {/if}
    </div>
{/snippet}

{#snippet lastUsedCell(t: ApiToken)}
    {#if t.lastUsedAt}
        {formatDateTime(t.lastUsedAt)}
    {:else}
        <span class="text-on-surface-faint italic">Never</span>
    {/if}
{/snippet}

{#snippet expiresCell(t: ApiToken)}
    {#if !t.expiresAt}
        <span class="text-on-surface-faint">Never</span>
    {:else if new Date(t.expiresAt) < new Date()}
        <Badge variant="danger" size="sm">Expired</Badge>
    {:else}
        {new Date(t.expiresAt).toLocaleDateString()}
    {/if}
{/snippet}

{#snippet revokeAction(t: ApiToken)}
    <button
        class="text-on-surface-faint hover:bevel-danger-soft-text hover:text-danger-soft-text rounded-[3px] p-1.5"
        title="Revoke token"
        aria-label="Revoke token {t.name}"
        onclick={() => (revokeTarget = t)}
    >
        <Trash size={16} />
    </button>
{/snippet}

{#snippet pager()}
    <CursorPager {pages} count={tokens.length} bind:pageSize />
{/snippet}

{#snippet footer()}
    {#if view === "form"}
        <div class="flex w-full justify-end gap-3">
            <Button variant="ghost" onclick={() => (createOpen = false)}>Cancel</Button>
            <Button variant="primary" type="submit" form="create-api-token" loading={creating}
                >Create token</Button
            >
        </div>
    {:else}
        <div class="flex w-full justify-end">
            <Button variant="primary" onclick={() => (createOpen = false)}>Done</Button>
        </div>
    {/if}
{/snippet}

<PageContainer>
    <PageTitle title="API tokens" parents={[{ label: "Settings", href: "/settings" }]}>
        {#snippet actions()}
            <Button
                size="sm"
                variant="primary"
                onclick={openCreate}
                disabled={!canManage}
                title={!canManage ? requiresPermission("org.manage.tokens") : undefined}
            >
                {#snippet icon()}<Plus size={16} />{/snippet}
                Create token
            </Button>
        {/snippet}
    </PageTitle>

    <!-- No tokens: say what one is for instead of an empty table. -->
    {#if tokens.length === 0 && pages.index === 0}
        <EmptyState
            icon={Key}
            title="No API tokens yet"
            description="A token lets a script or CI job call the Station API: start a run, read its result."
        >
            {#snippet actions()}
                <Link href="/api-docs/" variant="muted">API reference</Link>
            {/snippet}
        </EmptyState>
    {:else}
        <DataGrid
            footer={pagerVisible(pages, tokens.length) ? pager : undefined}
            columns={[
                { key: "name", label: "Token", render: nameCell },
                { key: "permissions", label: "Permissions", render: permsCell },
                { key: "lastUsedAt", label: "Last used", width: "180px", render: lastUsedCell },
                { key: "expiresAt", label: "Expires", width: "130px", render: expiresCell },
            ]}
            data={tokens}
            rowKey="id"
        >
            {#snippet rowAction(t)}
                {#if canManage}{@render revokeAction(t)}{/if}
            {/snippet}
        </DataGrid>
    {/if}
</PageContainer>

<Modal
    bind:open={createOpen}
    title={view === "form" ? "Create API token" : "Token created"}
    size="lg"
    closable={view !== "result"}
    {footer}
>
    {#if view === "form"}
        <!-- A real form so Enter creates the token; the footer button submits it. -->
        <form
            id="create-api-token"
            class="space-y-4"
            onsubmit={(e) => {
                e.preventDefault();
                submit();
            }}
        >
            <Input
                label="Name"
                bind:value={name}
                placeholder="e.g. GitHub Actions deploy"
                maxlength={64}
            />
            <Select
                label="Expiration"
                bind:value={expiry}
                options={[
                    { value: "30d", label: "30 days" },
                    { value: "90d", label: "90 days" },
                    { value: "1y", label: "1 year" },
                    { value: "never", label: "Never" },
                ]}
            />
            <Select
                label="Permissions"
                bind:value={preset}
                options={[
                    { value: "trigger", label: "Trigger runs (view and run tasks)" },
                    { value: "read", label: "Read-only (view everything)" },
                    { value: "custom", label: "Custom" },
                ]}
            />
            {#if preset === "custom"}
                <div class="grid gap-2 sm:grid-cols-2">
                    {#each grantable as p (p.id)}
                        <Checkbox
                            size="sm"
                            label={p.label}
                            description={p.id}
                            checked={custom.includes(p.id)}
                            onchange={(e) => toggleCustom(p.id, e.currentTarget.checked)}
                        />
                    {/each}
                </div>
            {:else}
                <p class="text-on-surface-muted text-xs">
                    Grants: {chosen.map(permissionLabel).join(", ") || "nothing you hold"}
                </p>
            {/if}
            {#if formError}<Alert variant="danger" title={formError} />{/if}
        </form>
    {:else}
        <div class="space-y-5">
            <div class="space-y-2">
                <p class="text-on-surface text-sm font-medium">
                    Copy your token now. It won't be shown again.
                </p>
                <div class="flex items-center gap-2">
                    <Input
                        readonly
                        value={createdToken}
                        class="bg-surface text-on-surface min-w-0 flex-1 font-mono text-sm font-medium"
                    />
                    <Button
                        variant="secondary"
                        class="shrink-0"
                        aria-label="Copy token"
                        onclick={() => tokenCopy.copy(createdToken)}
                    >
                        {#snippet icon()}
                            {#if tokenCopy.copied}
                                <Check size={16} class="text-success" />
                            {:else}
                                <Copy size={16} />
                            {/if}
                        {/snippet}
                    </Button>
                </div>
            </div>
            <div>
                <p class="text-on-surface-muted mb-1.5 text-xs font-medium">
                    Dispatch a task from CI
                </p>
                {#if tasks.length > 0}
                    <Select
                        class="mb-2"
                        size="sm"
                        searchable
                        placeholder="Pick a task to fill in its ids"
                        bind:value={sampleTaskId}
                        options={tasks.map((t) => ({
                            value: t.id,
                            label: taskRef(t.runnerId, t.name),
                        }))}
                    />
                {/if}
                <CodeBlock code={curl} size="sm" class="text-left" />
                <p class="text-on-surface-muted mt-1.5 text-xs">
                    Every endpoint is in the
                    <Link href="{origin}/api-docs/" external>API reference</Link>.
                </p>
            </div>
        </div>
    {/if}
</Modal>

<AlertDialog
    open={!!revokeTarget}
    title="Revoke token?"
    confirmLabel="Revoke token"
    confirmVariant="danger"
    onConfirm={confirmRevoke}
    onCancel={() => (revokeTarget = null)}
>
    <div class="text-on-surface-muted space-y-3">
        <p>
            Revoke <strong>{revokeTarget?.name}</strong>
            <span class="bg-surface-sunken text-on-surface rounded-[3px] px-1 font-mono"
                >rwapi_{revokeTarget?.hint}</span
            >?
        </p>
        <div
            class="text-danger-soft-text bevel-danger-soft-text flex items-start gap-3 rounded-[3px] border border-transparent p-3 text-sm"
        >
            <TriangleAlert size={18} class="mt-0.5 shrink-0" />
            <p>Anything using this token stops working immediately.</p>
        </div>
    </div>
</AlertDialog>
