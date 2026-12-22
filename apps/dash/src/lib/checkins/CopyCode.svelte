<!-- Code to paste elsewhere, under the place it goes, with a named Copy. -->
<script lang="ts">
    import type { Snippet } from "svelte";
    import { Button, CodeBlock } from "@runwisp/ui";
    import { CopyFeedback } from "@runwisp/ui/utils/clipboard.svelte.js";
    import { toastError } from "#lib/api/errors.js";

    let {
        where,
        code,
        primary = false,
        disabled = false,
        onCopied,
        children,
    }: {
        where: string;
        code: string;
        primary?: boolean;
        disabled?: boolean;
        /** Copied with the button, or by hand. */
        onCopied?: () => void;
        /** The code with its marks, when it has some. */
        children?: Snippet;
    } = $props();

    const feedback = new CopyFeedback();
    async function copy() {
        if (await feedback.copy(code)) onCopied?.();
        else toastError(null, "The browser blocked copying. Select the text and copy it.");
    }
</script>

<div>
    <div class="mb-1.5 flex min-h-8 items-center justify-between gap-3">
        <span class="font-mono text-xs font-medium text-on-surface-muted">{where}</span>
        <Button size="sm" variant={primary ? "primary" : "secondary"} {disabled} onclick={copy}
            >{feedback.copied ? "Copied" : "Copy"}</Button
        >
    </div>
    <div oncopy={() => !disabled && onCopied?.()}>
        <CodeBlock
            {code}
            {children}
            variant="surface"
            size="sm"
            copyable={false}
            class="[&_pre]:break-all [&_pre]:whitespace-pre-wrap"
        />
    </div>
</div>
