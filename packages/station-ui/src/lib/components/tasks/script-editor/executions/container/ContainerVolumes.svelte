<script lang="ts">
    import { Plus, Trash } from "@lucide/svelte";
    import { Button, Input, Checkbox } from "@runwisp/ui";
    import type { VolumeMount } from "../../container/types.js";

    interface Props {
        volumes: VolumeMount[];
        readonly?: boolean;
    }

    let { volumes = $bindable(), readonly = false }: Props = $props();

    function addVolume() {
        volumes = [...volumes, { host: "", container: "", readonly: false }];
    }

    function removeVolume(index: number) {
        volumes = volumes.filter((_, i) => i !== index);
    }

    function updateVolume(index: number, field: keyof VolumeMount, value: string | boolean) {
        volumes = volumes.map((v, i) => (i === index ? { ...v, [field]: value } : v));
    }
</script>

<div class="space-y-4">
    <div class="flex items-center justify-between">
        <div>
            <div class="text-on-surface text-sm font-semibold">Volume mounts</div>
            <div class="text-on-surface-muted mt-0.5 text-sm">
                Mount host directories into the container. The runner allows only paths under /tmp
                or its working directory.
            </div>
        </div>
        <Button variant="secondary" size="sm" onclick={addVolume} disabled={readonly}>
            {#snippet icon()}<Plus size={14} />{/snippet}
            Add volume
        </Button>
    </div>

    {#if volumes.length === 0}
        <div
            class="border-outline-hover bg-surface text-on-surface-muted rounded-md border border-dashed px-4 py-3 text-sm"
        >
            No volumes configured. Most tasks don't need volume mounts.
        </div>
    {:else}
        <div class="space-y-2">
            {#each volumes as vol, i (i)}
                <div class="grid grid-cols-[1fr_1fr_auto_40px] items-start gap-2">
                    <div>
                        <Input
                            placeholder="/tmp/data"
                            disabled={readonly}
                            value={vol.host}
                            oninput={(e) =>
                                updateVolume(
                                    i,
                                    "host",
                                    (e.currentTarget as HTMLInputElement).value,
                                )}
                        />
                    </div>
                    <Input
                        placeholder="/container/path"
                        disabled={readonly}
                        value={vol.container}
                        oninput={(e) =>
                            updateVolume(
                                i,
                                "container",
                                (e.currentTarget as HTMLInputElement).value,
                            )}
                    />
                    <Checkbox
                        size="sm"
                        label="RO"
                        class="items-center pt-2.5 select-none"
                        checked={vol.readonly}
                        disabled={readonly}
                        onchange={() => updateVolume(i, "readonly", !vol.readonly)}
                    />
                    <button
                        type="button"
                        class="border-outline bg-surface-raised text-on-surface-muted hover:bg-surface-sunken hover:text-danger inline-flex h-10 w-10 items-center justify-center rounded-md border shadow-sm disabled:cursor-not-allowed disabled:opacity-50"
                        title="Remove"
                        disabled={readonly}
                        onclick={() => removeVolume(i)}
                    >
                        <Trash size={16} />
                    </button>
                </div>
            {/each}
        </div>
    {/if}
</div>
