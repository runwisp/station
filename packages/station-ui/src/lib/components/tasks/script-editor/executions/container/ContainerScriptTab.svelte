<script lang="ts">
    import CodeEditor from "../../CodeEditor.svelte";
    import type { BaseImageFamily } from "../../container/types.js";
    import { BASE_IMAGES } from "../../container/base-images.js";
    import type { DetectedFeature } from "../../container/types.js";
    import { PACKAGE_REGISTRY } from "../../container/package-registry.js";
    import { Badge } from "@runwisp/ui";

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
        <div class="text-on-surface-muted text-sm">
            Running on <span class="text-on-surface font-medium"
                >{imageDef.label} {imageDef.tag}</span
            >
        </div>

        {#if featureLabels.length > 0}
            <div class="text-on-surface-muted flex items-center gap-1.5 text-xs">
                <span>Detected:</span>
                {#each featureLabels as label (label)}
                    <Badge size="sm">{label}</Badge>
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
        {readonly}
        rows={16}
        placeholder={shellScriptPlaceholder}
    />
</div>
