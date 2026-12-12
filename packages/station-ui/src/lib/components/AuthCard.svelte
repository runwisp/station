<script lang="ts">
    import type { Snippet } from "svelte";
    import { Logo } from "@runwisp/ui";
    import Wordmark from "./Wordmark.svelte";

    interface Props {
        /** Line under the wordmark. */
        subtitle?: string;
        /** More header content under the wordmark, such as a status icon and heading. */
        header?: Snippet;
        /** False drops the wordmark header, for a card that brings its own. */
        brand?: boolean;
        class?: string;
        children: Snippet;
    }

    let { subtitle, header, brand = true, class: className = "", children }: Props = $props();
</script>

<!-- The signed-out pages' frame: the backdrop and one centered card. -->
<div class="auth-page flex min-h-screen items-center justify-center p-6 {className}">
    <div class="w-full max-w-md">
        <div class="frost frost-raised shadow-float rounded-[3px] p-8">
            <div class="space-y-6">
                {#if brand}
                    <div
                        class="flex flex-col items-center text-center {header
                            ? 'space-y-4'
                            : 'space-y-2'}"
                    >
                        <div class="flex items-center gap-2">
                            <Logo size="xl" />
                            <h1><Wordmark class="text-2xl" /></h1>
                        </div>
                        {#if subtitle}
                            <p class="text-on-surface-muted text-base">{subtitle}</p>
                        {/if}
                        {@render header?.()}
                    </div>
                {/if}
                {@render children()}
            </div>
        </div>
    </div>
</div>
