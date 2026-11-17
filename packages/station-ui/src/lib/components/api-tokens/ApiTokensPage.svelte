<!--
  Org API tokens: list, create (name + expiry + permission preset), revoke.
  Creation is a view swap inside one modal; the plaintext token is shown once
  together with a ready-to-run curl that dispatches a run.
-->

<script lang="ts">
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
        Input,
        Link,
        Modal,
        PageContainer,
        PageHeader,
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
    import CursorPager from "../crud/CursorPager.svelte";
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
        class="text-on-surface-faint hover:bg-danger-soft hover:text-danger-soft-text rounded-md p-1.5 transition-colors"
        title="Revoke token"
        aria-label="Revoke token {t.name}"
        onclick={() => (revokeTarget = t)}
    >
        <Trash size={16} />
    </button>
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
    <PageHeader class="mb-6" title="API tokens">
        {#snippet subtitle()}
            Let CI and scripts trigger runs and read data without a browser session. Every endpoint
            is in the <Link href="/api-docs/" external>API reference</Link>.
        {/snippet}
        {#snippet actions()}
            <Button
                variant="primary"
                onclick={openCreate}
                disabled={!canManage}
                title={!canManage ? requiresPermission("org.manage.tokens") : undefined}
            >
                {#snippet icon()}<Plus size={16} />{/snippet}
                Create token
            </Button>
        {/snippet}
    </PageHeader>

    <DataGrid
        emptyMessage="No API tokens yet."
        columns={[
            { key: "name", label: "Token", render: nameCell },
            { key: "permissions", label: "Permissions", render: permsCell },
            { key: "lastUsedAt", label: "Last used", width: "180px", render: lastUsedCell },
            { key: "expiresAt", label: "Expires", width: "130px", render: expiresCell },
        ]}
        data={tokens}
        rowKey="id"
        class="border-outline shadow-sm"
    >
        {#snippet rowAction(t)}
            {#if canManage}{@render revokeAction(t)}{/if}
        {/snippet}
        {#snippet footer()}
            <CursorPager {pages} count={tokens.length} bind:pageSize />
        {/snippet}
    </DataGrid>
</PageContainer>

