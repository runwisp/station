<script lang="ts">
    import { Plus, GripVertical } from "@lucide/svelte";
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
        return `${img.label} ${img.tag} detected in your script`;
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

