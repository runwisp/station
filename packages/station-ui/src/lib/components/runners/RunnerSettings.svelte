<!--
  The runner's one editable setting, its capacity limit (what a task does when
  it is full is the task's own setting). A bare field, rendered inside the
  Overview's capacity panel beside the "running now" count it caps. Tokens sit
  beside the connections they authorize; Delete and Disable live in the
  header's menu.
-->

<script lang="ts">
    import Eyebrow from "../Eyebrow.svelte";
    import { Input, Button } from "@runwisp/ui";

    let {
        concurrencyLimit = $bindable(),
        onSave,
        isSaving = false,
        dirty = false,
    } = $props<{
        concurrencyLimit: number | null;
        onSave?: () => Promise<void>;
        isSaving?: boolean;
        dirty?: boolean;
    }>();
</script>

<div>
    <Eyebrow as="label" for="runner-concurrency-limit">Max parallel runs</Eyebrow>
    <div class="mt-1 flex items-center gap-2">
        <div class="min-w-0 flex-1">
            <Input
                id="runner-concurrency-limit"
                type="number"
                min={1}
                bind:value={concurrencyLimit}
                placeholder="Unlimited"
                disabled={!onSave}
            />
        </div>
        {#if onSave}
            <Button variant="primary" onclick={onSave} loading={isSaving} disabled={!dirty}>
                Save
            </Button>
        {/if}
    </div>
    <p class="text-on-surface-muted mt-1.5 text-xs">
        Across all of this runner's daemons. Leave empty for no limit.
    </p>
</div>
