<!-- Shown on a runwisp.toml task its runner's TOML no longer declares. -->
<script lang="ts">
    import { Alert, formatAge } from "@runwisp/ui";

    let { deletedAt }: { deletedAt: Date } = $props();
</script>

<Alert variant="warning">
    <p>
        <span class="text-on-surface font-semibold"
            >Removed from the runner's runwisp.toml {formatAge(deletedAt)}.</span
        >
        <span class="text-on-surface-muted"
            >It won't run or take edits, and it's deleted with its runs a week after removal unless
            the file declares it again.</span
        >
    </p>
</Alert>
