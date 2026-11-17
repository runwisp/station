<script lang="ts">
    import { fly } from "svelte/transition";
    import { Plus, X, Server, Trash } from "@lucide/svelte";
    import { Input, Select, Checkbox, Button, Separator } from "@runwisp/ui";
    import type { Permission } from "@runwisp/station-common";
    import { SvelteMap, SvelteSet } from "svelte/reactivity";
    import type { GranularPreset } from "./utils.js";

    let {
        systemPermissions,
        selectedPermissions = $bindable([]),
        readOnly = false,
        granularPresets = [],
    } = $props<{
        systemPermissions: Permission[];
        selectedPermissions: string[];
        readOnly?: boolean;
        granularPresets?: GranularPreset[];
    }>();

    let customPermissionInput = $state("");
    let selectedPresetId = $state<string>("");
    let newResourceValue = $state<string>("");
    let newResourceOptions = $state<{ label: string; value: string }[]>([]);
    let resourceLabels = $state<Record<string, string>>({});

    const isSystem = (id: string) => systemPermissions.some((sp: Permission) => sp.id === id);

    function getOrCreatePresetMap(
        blocks: SvelteMap<string, SvelteMap<string, SvelteSet<string>>>,
        presetId: string,
    ) {
        let presetMap = blocks.get(presetId);
        if (!presetMap) {
            presetMap = new SvelteMap();
            blocks.set(presetId, presetMap);
        }
        return presetMap;
    }

    function getOrCreateResourceSet(
        presetMap: SvelteMap<string, SvelteSet<string>>,
        resourceId: string,
    ) {
        let resourceActions = presetMap.get(resourceId);
        if (!resourceActions) {
            resourceActions = new SvelteSet();
            presetMap.set(resourceId, resourceActions);
        }
        return resourceActions;
    }

    function processGranularPermission(
        p: string,
        blocks: SvelteMap<string, SvelteMap<string, SvelteSet<string>>>,
    ) {
        if (isSystem(p)) return;

        for (const preset of granularPresets) {
            const resourceId = preset.match(p);
            if (!resourceId) continue;

            const action = preset.actions.find(
                (a: { label: string; value: string }) => preset.format(resourceId, a.value) === p,
            );

            if (action) {
                const presetMap = getOrCreatePresetMap(blocks, preset.id);
                const resourceActions = getOrCreateResourceSet(presetMap, resourceId);
                resourceActions.add(action.value);
            }
            break;
        }
    }

    const granularBlocks = $derived.by(() => {
        const blocks = new SvelteMap<string, SvelteMap<string, SvelteSet<string>>>();

        granularPresets.forEach((p: GranularPreset) => blocks.set(p.id, new SvelteMap()));

        selectedPermissions.forEach((p: string) => processGranularPermission(p, blocks));

        return blocks;
    });

    const rawCustomPermissions = $derived(
        selectedPermissions.filter((p: string) => {
            if (isSystem(p)) return false;
            for (const preset of granularPresets) {
                const resourceId = preset.match(p);
                if (resourceId) {
                    return false;
                }
            }
            return true;
        }),
    );

    function updateBlockAction(
        preset: GranularPreset,
        resourceId: string,
        actionValue: string,
        checked: boolean,
    ) {
        if (readOnly) return;
        const permString = preset.format(resourceId, actionValue);

        if (checked) {
            if (!selectedPermissions.includes(permString)) {
                selectedPermissions = [...selectedPermissions, permString];
            }
        } else {
            selectedPermissions = selectedPermissions.filter((p: string) => p !== permString);
        }
    }

    function removeBlock(preset: GranularPreset, resourceId: string) {
        if (readOnly) return;
        const toRemove = preset.actions.map((a: { label: string; value: string }) =>
            preset.format(resourceId, a.value),
        );
        selectedPermissions = selectedPermissions.filter((p: string) => !toRemove.includes(p));
    }

    function addCustomPermission() {
        if (readOnly || !customPermissionInput) return;
        const val = customPermissionInput.trim();
        if (val && !selectedPermissions.includes(val)) {
            selectedPermissions = [...selectedPermissions, val];
            customPermissionInput = "";
        }
    }

    function removeCustomPermission(perm: string) {
        if (readOnly) return;
        selectedPermissions = selectedPermissions.filter((p: string) => p !== perm);
    }

    async function handlePresetSearch(query: string) {
        if (!selectedPresetId) return;
        const preset = granularPresets.find((p: GranularPreset) => p.id === selectedPresetId);
        if (preset) {
            newResourceOptions = await preset.fetchResources(query);
        }
    }

    function handleAddBlock() {
        if (!selectedPresetId || !newResourceValue) return;
        const preset = granularPresets.find((p: GranularPreset) => p.id === selectedPresetId);
        if (!preset) return;

        const option = newResourceOptions.find((o) => o.value === newResourceValue);
        if (option) {
            resourceLabels[newResourceValue] = option.label;
        }

        const defaultAction = preset.actions[0];
        if (defaultAction) {
            updateBlockAction(preset, newResourceValue, defaultAction.value, true);
        }

        newResourceValue = "";
    }

    $effect(() => {
        if (!selectedPresetId && granularPresets.length > 0) {
            selectedPresetId = granularPresets[0].id;
        }
    });
</script>

