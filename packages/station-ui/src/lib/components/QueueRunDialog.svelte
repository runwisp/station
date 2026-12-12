<script lang="ts">
    import { AlertDialog } from "@runwisp/ui";

    interface Props {
        open?: boolean;
        /** Names the offline runner, such as "build-1 is offline". */
        title: string;
        onConfirm: () => void;
    }

    let { open = $bindable(false), title, onConfirm }: Props = $props();
</script>

<!-- Run now on an offline runner only queues the run: confirm that first. -->
<AlertDialog
    bind:open
    {title}
    description="The run will wait until the runner reconnects, then start."
    confirmLabel="Queue run"
    confirmVariant="primary"
    cancelLabel="Cancel"
    {onConfirm}
/>
