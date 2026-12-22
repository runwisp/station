<!-- A check-in that was set up but never pinged: what its job needs, again. -->
<script lang="ts">
    import { Card, StatusDot, Tabs } from "@runwisp/ui";
    import { toastError } from "#lib/api/errors.js";
    import { fetchPingKey } from "./api.js";
    import CopyCode from "./CopyCode.svelte";
    import { pingUrl, SETUP_KINDS, snippet, testPing, type SetupKind } from "./setup.js";

    let {
        name,
        orgId,
        origin,
        canEdit,
    }: { name: string; orgId: string; origin: string; canEdit: boolean } = $props();

    let kind = $state<SetupKind>("cron");
    let key = $state("");
    $effect(() => {
        if (!canEdit || !orgId) return;
        fetchPingKey(orgId).then(
            (k) => (key = k.key),
            (err) => toastError(err, "Couldn't load the ping key."),
        );
    });
    const urlOf = (n: string) => pingUrl(origin, key || "…", n);
    const code = $derived(snippet(kind, urlOf(name), name));
    const test = $derived(testPing(kind, urlOf, [name]));
</script>

<Card padding="lg" class="max-w-4xl">
    <div class="space-y-5">
        <p class="flex items-center gap-2 text-sm text-on-surface-muted">
            <StatusDot tone="muted" pulse /> Waiting for the first ping
        </p>
        {#if canEdit}
            <Tabs
                tabs={[...SETUP_KINDS]}
                activeTab={kind}
                onChange={(id) => (kind = id as SetupKind)}
                variant="enclosed"
                scrollable
            />
            <CopyCode where={code.where} code={code.code} primary disabled={!key} />
            <CopyCode where={test.where} code={test.code} disabled={!key} />
        {/if}
    </div>
</Card>
