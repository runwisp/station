<script lang="ts">
    import { Plus, Trash } from "@lucide/svelte";
    import { Button, Input, Select } from "@runwisp/ui";
    import type { PortMapping } from "../../container/types.js";

    interface Props {
        ports: PortMapping[];
        readonly?: boolean;
    }

    let { ports = $bindable(), readonly = false }: Props = $props();

    function addPort() {
        ports = [...ports, { host: 8080, container: 80, protocol: "tcp" as const }];
    }

    function removePort(index: number) {
        ports = ports.filter((_, i) => i !== index);
    }

    // A cleared field stays NaN (blank), not a silent 0; the editor's save
    // check names the port until it holds 1 to 65535.
    function updatePort(index: number, field: keyof PortMapping, value: number | string) {
        ports = ports.map((p, i) => (i === index ? { ...p, [field]: value } : p));
    }

    const PROTOCOLS = [
        { value: "tcp", label: "TCP" },
        { value: "udp", label: "UDP" },
    ];
</script>

<div class="space-y-3">
    <div class="flex items-center justify-between">
        <div class="text-on-surface-muted text-sm">
            Expose container ports on the host. Most cron tasks don't need this.
        </div>
        <Button variant="secondary" size="sm" onclick={addPort} disabled={readonly}>
            {#snippet icon()}<Plus size={14} />{/snippet}
            Add port
        </Button>
    </div>

    {#if ports.length === 0}
        <div
            class="border-outline-hover bg-surface text-on-surface-muted rounded-[3px] border border-dashed px-4 py-3 text-sm"
        >
            No port mappings.
        </div>
    {:else}
        <div class="space-y-2">
            <div
                class="text-on-surface-muted grid grid-cols-[1fr_1fr_80px_40px] gap-2 px-1 text-xs font-medium"
            >
                <span>Host port</span>
                <span>Container port</span>
                <span>Protocol</span>
                <span></span>
            </div>
            {#each ports as port, i (i)}
                <div class="grid grid-cols-[1fr_1fr_80px_40px] gap-2">
                    <Input
                        type="number"
                        min="1"
                        max="65535"
                        step="1"
                        class="[&_input]:px-2"
                        placeholder="8080"
                        disabled={readonly}
                        value={port.host}
                        oninput={(e) =>
                            updatePort(
                                i,
                                "host",
                                (e.currentTarget as HTMLInputElement).valueAsNumber,
                            )}
                    />
                    <Input
                        type="number"
                        min="1"
                        max="65535"
                        step="1"
                        class="[&_input]:px-2"
                        placeholder="80"
                        disabled={readonly}
                        value={port.container}
                        oninput={(e) =>
                            updatePort(
                                i,
                                "container",
                                (e.currentTarget as HTMLInputElement).valueAsNumber,
                            )}
                    />
                    <Select
                        disabled={readonly}
                        value={port.protocol}
                        options={PROTOCOLS}
                        onchange={(v) => updatePort(i, "protocol", String(v))}
                    />
                    <button
                        type="button"
                        class="bevel-neutral text-on-surface-muted hover:bevel-danger-soft-text hover:text-danger-soft-text inline-flex h-10 w-10 items-center justify-center rounded-[3px] disabled:cursor-not-allowed disabled:opacity-50"
                        title="Remove"
                        disabled={readonly}
                        onclick={() => removePort(i)}
                    >
                        <Trash size={16} />
                    </button>
                </div>
            {/each}
        </div>
    {/if}
</div>
