<script lang="ts">
    import { Plus, GripVertical, ArrowUp, ArrowDown } from "@lucide/svelte";
    import { Select, Button, Input, Textarea } from "@runwisp/ui";
    import type { SelectOption } from "@runwisp/ui/components/Select.svelte";
    import EnvironmentBlock from "./EnvironmentBlock.svelte";
    import DockerfilePreview from "./DockerfilePreview.svelte";
    import type { BaseImageFamily, DockerfileBlock } from "../../container/types.js";
    import { BASE_IMAGES, BASE_IMAGE_FAMILIES } from "../../container/base-images.js";
    import { PACKAGE_REGISTRY, PACKAGE_KEYS } from "../../container/package-registry.js";
    import {
        createCustomBlock,
        packageInstall,
        regenerateBlock,
    } from "../../container/block-assembler.js";

    interface Props {
        baseImage: BaseImageFamily;
        blocks: DockerfileBlock[];
        dockerfile: string;
        suggestedImage?: BaseImageFamily;
        readonly?: boolean;
        onBaseImageChange?: (family: BaseImageFamily) => void;
    }

    let {
        baseImage,
        blocks = $bindable(),
        dockerfile,
        suggestedImage,
        readonly = false,
        onBaseImageChange,
    }: Props = $props();

    let showAddPackage = $state(false);
    let showAddCustom = $state(false);
    let newCustomLabel = $state("");
    let newCustomDockerfile = $state("");
    let draggingIdx = $state<number | null>(null);
    let dragOverIdx = $state<number | null>(null);

    const imageOptions = $derived<SelectOption[]>(
        BASE_IMAGE_FAMILIES.map((family) => {
            const img = BASE_IMAGES[family];
            return {
                value: family,
                label: `${img.label} ${img.tag}`,
                description: img.description,
            };
        }),
    );

    const imageSuggestionLabel = $derived.by(() => {
        if (!suggestedImage || suggestedImage === baseImage) return null;
        const img = BASE_IMAGES[suggestedImage];
        return `${img.label} ${img.tag}`;
    });

    const installedPackageKeys = $derived(
        new Set(blocks.filter((b) => b.id.startsWith("pkg-")).map((b) => b.id.replace("pkg-", ""))),
    );

    const availablePackages = $derived<SelectOption[]>(
        PACKAGE_KEYS.filter((key) => !installedPackageKeys.has(key)).map((key) => ({
            value: key,
            label: PACKAGE_REGISTRY[key].label,
        })),
    );

    function handleImageChange(val: unknown) {
        const family = val as BaseImageFamily;
        onBaseImageChange?.(family);
    }

    function acceptSuggestedImage() {
        if (!suggestedImage) return;
        onBaseImageChange?.(suggestedImage);
    }

    function updateBlock(index: number, update: Partial<DockerfileBlock>) {
        blocks = blocks.map((b, i) => (i === index ? { ...b, ...update } : b));
    }

    function toggleBlock(index: number, enabled: boolean) {
        updateBlock(index, { enabled, pinned: true });
    }

    function editBlock(index: number, dockerfile: string) {
        updateBlock(index, { dockerfile, modified: true, pinned: true });
    }

    function pinBlock(index: number) {
        updateBlock(index, { pinned: true });
    }

    function unpinBlock(index: number) {
        updateBlock(index, { pinned: false });
    }

    function removeBlock(index: number) {
        blocks = blocks.filter((_, i) => i !== index);
    }

    function resetBlock(index: number) {
        const block = blocks[index];
        const regenerated = regenerateBlock(block, baseImage);
        if (regenerated) {
            blocks = blocks.map((b, i) => (i === index ? regenerated : b));
        }
    }

    function addPackage(val: unknown) {
        const key = val as string;
        const install = packageInstall(key, baseImage);
        if (!install) return;

        const block: DockerfileBlock = {
            id: `pkg-${key}`,
            reason: "Manually added",
            enabled: true,
            autoDetected: false,
            modified: false,
            pinned: true,
            ...install,
        };

        blocks = [...blocks, block];
        showAddPackage = false;
    }

    function addCustomBlock() {
        if (!newCustomDockerfile.trim()) return;
        const block = createCustomBlock(newCustomLabel, newCustomDockerfile);
        blocks = [...blocks, block];
        newCustomLabel = "";
        newCustomDockerfile = "";
        showAddCustom = false;
    }

    function handleDragStart(index: number) {
        draggingIdx = index;
    }

    function handleDragOver(event: DragEvent, index: number) {
        event.preventDefault();
        dragOverIdx = index;
    }

    // Drag, or the Move up/down buttons for keyboard and touch. The first
    // and last block keep the button's space but not the button.
    const MOVE =
        "text-on-surface-faint hover:bevel-neutral hover:text-on-surface rounded-[3px] p-1";
    function moveBlock(from: number, to: number) {
        const reordered = [...blocks];
        const [moved] = reordered.splice(from, 1);
        reordered.splice(to, 0, moved);
        blocks = reordered;
    }

    function handleDrop(index: number) {
        if (draggingIdx !== null && draggingIdx !== index) moveBlock(draggingIdx, index);
        draggingIdx = null;
        dragOverIdx = null;
    }

    function handleDragEnd() {
        draggingIdx = null;
        dragOverIdx = null;
    }
</script>

<div class="space-y-5">
    <!-- Base image selection -->
    <div>
        <Select
            label="Base image"
            options={imageOptions}
            value={baseImage}
            onchange={handleImageChange}
            disabled={readonly}
        />

        {#if imageSuggestionLabel && !readonly}
            <Button variant="secondary" size="sm" class="mt-2" onclick={acceptSuggestedImage}>
                Use {imageSuggestionLabel}
            </Button>
        {/if}
    </div>

    <!-- Package blocks -->
    <div class="space-y-3">
        <div class="flex items-center justify-between">
            <div class="text-on-surface text-sm font-semibold">Packages and setup</div>
            {#if !readonly}
                <div class="flex items-center gap-2">
                    <Button
                        variant="secondary"
                        size="sm"
                        onclick={() => (showAddPackage = !showAddPackage)}
                    >
                        {#snippet icon()}<Plus size={14} />{/snippet}
                        Add package
                    </Button>
                    <Button
                        variant="secondary"
                        size="sm"
                        onclick={() => (showAddCustom = !showAddCustom)}
                    >
                        {#snippet icon()}<Plus size={14} />{/snippet}
                        Add block
                    </Button>
                </div>
            {/if}
        </div>

        {#if showAddPackage}
            <div>
                <Select
                    label="Add a package"
                    placeholder="Search packages…"
                    options={availablePackages}
                    searchable
                    onchange={addPackage}
                />
            </div>
        {/if}

        {#if showAddCustom}
            <div class="space-y-3">
                <div class="text-on-surface text-sm font-medium">Add custom Dockerfile block</div>
                <Input
                    placeholder="Label (e.g. Set up work directory)"
                    aria-label="Label"
                    bind:value={newCustomLabel}
                />
                <Textarea
                    rows={3}
                    placeholder="RUN mkdir -p /app/data"
                    aria-label="Dockerfile instructions"
                    bind:value={newCustomDockerfile}
                />
                <div class="flex justify-end gap-2">
                    <Button variant="ghost" size="sm" onclick={() => (showAddCustom = false)}>
                        Cancel
                    </Button>
                    <Button
                        variant="secondary"
                        size="sm"
                        onclick={addCustomBlock}
                        disabled={!newCustomDockerfile.trim()}
                    >
                        Add block
                    </Button>
                </div>
            </div>
        {/if}

        {#if blocks.length === 0}
            <p class="text-on-surface-muted text-sm">No packages</p>
        {:else}
            <div class="space-y-2" role="list">
                {#each blocks as block, i (block.id)}
                    <div
                        class="relative flex items-start gap-1 {draggingIdx === i
                            ? 'opacity-40'
                            : ''} {dragOverIdx === i && draggingIdx !== i
                            ? 'ring-ring rounded-[3px] ring-2'
                            : ''}"
                        draggable={!readonly}
                        ondragstart={() => handleDragStart(i)}
                        ondragover={(e) => handleDragOver(e, i)}
                        ondrop={() => handleDrop(i)}
                        ondragend={handleDragEnd}
                        role="listitem"
                    >
                        {#if !readonly}
                            <div class="flex flex-col items-center">
                                <div
                                    class="text-on-surface-faint hover:text-on-surface-muted flex h-9 cursor-grab items-center active:cursor-grabbing"
                                    aria-hidden="true"
                                >
                                    <GripVertical size={16} />
                                </div>
                                <button
                                    type="button"
                                    class={[MOVE, i === 0 && "invisible"]}
                                    aria-label="Move {block.label} up"
                                    onclick={() => moveBlock(i, i - 1)}
                                >
                                    <ArrowUp size={14} />
                                </button>
                                <button
                                    type="button"
                                    class={[MOVE, i === blocks.length - 1 && "invisible"]}
                                    aria-label="Move {block.label} down"
                                    onclick={() => moveBlock(i, i + 1)}
                                >
                                    <ArrowDown size={14} />
                                </button>
                            </div>
                        {/if}
                        <div class="min-w-0 flex-1">
                            <EnvironmentBlock
                                {block}
                                {readonly}
                                onToggle={(enabled) => toggleBlock(i, enabled)}
                                onEdit={(dockerfile) => editBlock(i, dockerfile)}
                                onPin={() => pinBlock(i)}
                                onUnpin={() => unpinBlock(i)}
                                onRemove={() => removeBlock(i)}
                                onReset={() => resetBlock(i)}
                            />
                        </div>
                    </div>
                {/each}
            </div>
        {/if}
    </div>

    <!-- Generated Dockerfile preview -->
    <DockerfilePreview {dockerfile} />
</div>
