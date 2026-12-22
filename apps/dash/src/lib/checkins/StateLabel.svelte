<!-- A state's dot and word, or for several machines "1 failed, 2 missed". -->
<script lang="ts">
    import { StatusDot } from "@runwisp/ui";
    import { STATES, TONE_TEXT, type CheckInState } from "./checkins.js";

    let { state, label = STATES[state].label }: { state: CheckInState; label?: string } = $props();
    const tone = $derived(STATES[state].tone);
</script>

<span class="flex items-center gap-2 text-sm font-medium whitespace-nowrap {TONE_TEXT[tone]}">
    <StatusDot {tone} />
    {label}
</span>
