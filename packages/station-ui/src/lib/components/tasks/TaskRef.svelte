<!--
  A task as users know it: runner/task on one line. When it doesn't fit, the
  grid shares the width equally between runner and name, each capped at its
  own length, and gives what one doesn't need to the other: a short runner
  stays whole next to a long name, and in a narrow cell both truncate evenly.
  justify-start keeps a wide cell from stretching the parts apart.

  The runner truncates from the left ("…wp-eu-west1/"): sibling runners differ
  at the end (eu-west1, eu-west2), and the ellipsis slack lands at the cell
  edge instead of before the slash. dir=rtl moves the ellipsis; the inner
  dir=ltr keeps the name itself in order.

  name is what shows (a task's displayName); fullName, when it differs, is
  the task's real name and goes in the hover title.
-->
<script lang="ts">
    let {
        runnerId,
        name,
        fullName,
        class: className = "",
    }: { runnerId: string; name: string; fullName?: string; class?: string } = $props();
</script>

<span
    class="grid min-w-0 grid-cols-[minmax(0,auto)_auto_minmax(0,auto)] justify-start {className}"
    title="{runnerId}/{fullName ?? name}"
>
    <span dir="rtl" class="text-on-surface-muted truncate font-normal"
        ><span dir="ltr">{runnerId}</span></span
    >
    <span class="text-on-surface-muted font-normal">/</span>
    <span class="truncate">{name}</span>
</span>
