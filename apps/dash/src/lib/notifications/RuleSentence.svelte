<script lang="ts">
    import { type NotifierDTO, type RouteDTO } from "#lib/api/notifications.js";
    import { isFailureKinds, kindPhrase, SEVERITIES } from "#lib/notifications/catalog.js";

    let { route, notifiers }: { route: RouteDTO; notifiers: NotifierDTO[] } = $props();

    function notifierName(id: string): string {
        return notifiers.find((n) => n.id === id)?.displayName ?? "(deleted channel)";
    }

    // "a run fails", "a run times out" → "a run fails or times out": one
    // phrase per subject (its first two words), in the rule's order.
    function kindGroups(kinds: string[]): string[] {
        const bySubject: Record<string, string[]> = {};
        for (const k of kinds) {
            const words = kindPhrase(k).split(" ");
            (bySubject[words.slice(0, 2).join(" ")] ??= []).push(words.slice(2).join(" "));
        }
        return Object.entries(bySubject).map(([subject, verbs]) => `${subject} ${orList(verbs)}`);
    }
    const orList = (xs: string[]) =>
        xs.length < 2 ? (xs[0] ?? "") : `${xs.slice(0, -1).join(", ")} or ${xs.at(-1)}`;

    const kinds = $derived(route.kinds ?? []);
    const groups = $derived(kindGroups(kinds));
    const globs = $derived(
        (route.taskGlob ?? "")
            .split(",")
            .map((g) => g.trim())
            .filter((g) => g && g !== "*"),
    );
    // Runner events have no task, so a rule only about runners leaves the
    // task scope out of its sentence.
    const mentionsTasks = $derived(
        kinds.length === 0 || kinds.some((k) => !k.startsWith("runner.")),
    );
</script>

<!-- One sentence per rule: "When anything fails or recovers on prod-1 → In-app inbox, Slack". -->
When
{#if kinds.length === 0}
    <span class="font-medium text-on-surface">anything</span> happens
{:else if isFailureKinds(kinds)}
    <span class="font-medium text-on-surface">anything fails or recovers</span>
{:else}
    {#each groups as g, i (g)}{i === 0 ? "" : i === groups.length - 1 ? " or " : ", "}<span
            class="font-medium text-on-surface">{g}</span
        >{/each}
{/if}
{#if route.minSeverity}
    with severity
    <span class="font-medium text-on-surface"
        >{(
            SEVERITIES.find((s) => s.value === route.minSeverity)?.label ?? route.minSeverity
        ).toLowerCase()}</span
    >
{/if}
{#if globs.length > 0 && mentionsTasks}
    in tasks matching
    {#each globs as g, i (g)}{i === 0 ? "" : i === globs.length - 1 ? " or " : ", "}<code
            class="font-medium text-on-surface">{g}</code
        >{/each}
{/if}
{#if route.runnerIds?.length}
    on <span class="font-medium text-on-surface">{orList(route.runnerIds)}</span>
{/if}
→
<span class="font-medium text-on-surface"
    >{(route.notifierIds ?? []).map(notifierName).join(", ") || "no channels"}</span
>
