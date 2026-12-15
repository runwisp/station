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
        <p class="text-on-surface-muted text-sm">
            The runner allows only paths under /tmp or its working directory.
        </p>
        {#if !readonly}
            <Button variant="secondary" size="sm" onclick={addVolume}>
                {#snippet icon()}<Plus size={14} />{/snippet}
                Add volume
            </Button>
        {/if}
    </div>

    {#if volumes.length === 0}
        <p class="text-on-surface-muted text-sm">No volumes</p>
    {:else}
        <div class="space-y-2">
            {#each volumes as vol, i (i)}
                <div class="grid grid-cols-[1fr_1fr_auto_40px] items-start gap-2">
                    <div>
                        <Input
                            placeholder="/tmp/data"
                            aria-label="Host path"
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
                        aria-label="Container path"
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
                    {#if readonly}
                        <div></div>
                    {:else}
                        <button
                            type="button"
                            class="bevel-neutral text-on-surface-muted hover:bevel-danger-soft-text hover:text-danger-soft-text inline-flex h-10 w-10 items-center justify-center rounded-[3px]"
                            title="Remove"
                            aria-label="Remove volume"
                            onclick={() => removeVolume(i)}
                        >
                            <Trash size={16} />
                        </button>
                    {/if}
                </div>
            {/each}
        </div>
    {/if}
</div>
