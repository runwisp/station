<script lang="ts">
    import CodeEditor from "../../CodeEditor.svelte";
    import type { BaseImageFamily } from "../../container/types.js";
    import { BASE_IMAGES } from "../../container/base-images.js";
    import type { DetectedFeature } from "../../container/types.js";
    import { PACKAGE_REGISTRY } from "../../container/package-registry.js";
    import { Zap, Mountain } from "@lucide/svelte";

    interface Props {
        script: string;
        baseImage: BaseImageFamily;
        detectedFeatures: DetectedFeature[];
        readonly?: boolean;
    }

    let { script = $bindable(), baseImage, detectedFeatures, readonly = false }: Props = $props();

    const imageDef = $derived(BASE_IMAGES[baseImage]);
    const featureLabels = $derived(
        detectedFeatures
            .map((f) => PACKAGE_REGISTRY[f.packageKey]?.label ?? f.packageKey)
            .slice(0, 5),
    );

    const shellScriptPlaceholder = '#!/bin/sh\nset -eu\n\necho "Hello from RunWisp"';
</script>

<div class="space-y-3">
    <div class="flex items-center justify-between gap-3">
        <div class="text-on-surface-muted flex items-center gap-2 text-sm">
            <Mountain size={14} class="text-on-surface-faint" />
            <span>
                Running on <span class="text-on-surface font-medium"
                    >{imageDef.label} {imageDef.tag}</span
                >
            </span>
        </div>

        {#if featureLabels.length > 0}
            <div class="text-on-surface-muted flex items-center gap-1.5 text-xs">
                <Zap size={12} class="text-warning" />
                <span>Detected:</span>
                {#each featureLabels as label (label)}
                    <span
                        class="text-warning-soft-text bevel-warning-soft-text rounded-[3px] border border-transparent px-1.5 py-0.5"
                    >
                        {label}
                    </span>
                {/each}
                {#if detectedFeatures.length > 5}
                    <span class="text-on-surface-faint">+{detectedFeatures.length - 5} more</span>
                {/if}
            </div>
        {/if}
    </div>

    <CodeEditor
        bind:value={script}
        language="shell"
        label="Shell script"
        hint="Your script runs inside the container. Tools you use are auto-installed."
        {readonly}
        rows={16}
        placeholder={shellScriptPlaceholder}
    />
</div>
