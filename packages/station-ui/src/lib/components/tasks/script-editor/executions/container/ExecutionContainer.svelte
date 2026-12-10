<script lang="ts">
    import { Terminal, Layers, Settings } from "@lucide/svelte";
    import type { Component } from "svelte";
    import { Tabs } from "@runwisp/ui";
    import ContainerScriptTab from "./ContainerScriptTab.svelte";
    import ContainerEnvironmentTab from "./ContainerEnvironmentTab.svelte";
    import ContainerRuntimeTab from "./ContainerRuntimeTab.svelte";
    import type { TaskContainerExecution } from "../../../task-script-schema.js";
    import type { KeyValue } from "../../KeyValueCollection.svelte";
    import type {
        BaseImageFamily,
        DetectedFeature,
        DockerfileBlock,
        VolumeMount,
        PortMapping,
    } from "../../container/types.js";
    import { analyzeScript, suggestBaseImage } from "../../container/script-analyzer.js";
    import { assembleDockerfile, reconcileBlocks } from "../../container/block-assembler.js";

    interface Props {
        execution: TaskContainerExecution;
        /** The image is chosen (saved, or picked): the script's suggestion isn't applied. */
        imagePicked?: boolean;
        readonly?: boolean;
    }

    let {
        execution = $bindable(),
        imagePicked = $bindable(false),
        readonly = false,
    }: Props = $props();

    type ContainerTab = "script" | "build" | "runtime";

    let activeTab = $state<ContainerTab>("script");
    let debounceTimer: ReturnType<typeof setTimeout> | undefined;
    let detectedFeatures = $state<DetectedFeature[]>([]);
    let suggestedImage = $state<BaseImageFamily | undefined>(undefined);

    // The child tabs bind to these arrays. The `?? []` reads below stay: the
    // parent can swap in a new execution object without remounting this.
    execution.blocks ??= [];
    execution.env ??= [];
    execution.volumes ??= [];
    execution.ports ??= [];

    const tabs = $derived.by(() => {
        const runtimeBadge = [
            ...(execution.env ?? []),
            ...(execution.volumes ?? []),
            ...(execution.ports ?? []),
        ].length;

        const items: { id: ContainerTab; label: string; icon: Component; badge?: string }[] = [
            { id: "script", label: "Script", icon: Terminal },
            { id: "build", label: "Build", icon: Layers },
            {
                id: "runtime",
                // Not "Runtime": the task page already has a Runtime tab.
                label: "Env & volumes",
                icon: Settings,
                badge: runtimeBadge > 0 ? String(runtimeBadge) : undefined,
            },
        ];
        return items;
    });

    const baseFamily = $derived((execution.baseImage || "alpine") as BaseImageFamily);

    // Generate the Dockerfile from blocks + base image + script
    const dockerfile = $derived(
        assembleDockerfile(baseFamily, execution.blocks ?? [], execution.script),
    );

    // Sync generated dockerfile to execution for JSON output
    $effect(() => {
        execution.dockerfile = dockerfile;
    });

    function runAnalysis(scriptContent: string) {
        const features = analyzeScript(scriptContent);
        detectedFeatures = features;

        const suggested = suggestBaseImage(features);
        suggestedImage = suggested;

        // Auto-switch only a fresh draft's image; otherwise the Build tab offers it.
        if (suggested && !imagePicked && !readonly) {
            execution.baseImage = suggested;
        }

        // Reconcile blocks with current detections
        const family = (execution.baseImage || "alpine") as BaseImageFamily;
        execution.blocks = reconcileBlocks(execution.blocks ?? [], features, family);
    }

    // Debounced script analysis
    $effect(() => {
        const currentScript = execution.script;
        if (debounceTimer) clearTimeout(debounceTimer);
        debounceTimer = setTimeout(() => {
            runAnalysis(currentScript);
        }, 300);

        return () => {
            if (debounceTimer) clearTimeout(debounceTimer);
        };
    });

    function handleBaseImageChange(family: BaseImageFamily) {
        imagePicked = true;
        execution.baseImage = family;
        // Re-reconcile blocks for the new image
        execution.blocks = reconcileBlocks(execution.blocks ?? [], detectedFeatures, family);
    }
</script>

<div class="space-y-4">
    <Tabs
        {tabs}
        {activeTab}
        onChange={(tab) => (activeTab = tab as ContainerTab)}
        variant="underline"
        scrollable
    />

    <div class="mt-4">
        {#if activeTab === "script"}
            <ContainerScriptTab
                bind:script={execution.script}
                baseImage={baseFamily}
                {detectedFeatures}
                {readonly}
            />
        {:else if activeTab === "build"}
            <ContainerEnvironmentTab
                baseImage={baseFamily}
                bind:blocks={execution.blocks as DockerfileBlock[]}
                {dockerfile}
                {suggestedImage}
                {readonly}
                onBaseImageChange={handleBaseImageChange}
            />
        {:else if activeTab === "runtime"}
            <ContainerRuntimeTab
                bind:env={execution.env as KeyValue[]}
                bind:volumes={execution.volumes as VolumeMount[]}
                bind:ports={execution.ports as PortMapping[]}
                {readonly}
            />
        {/if}
    </div>
</div>
