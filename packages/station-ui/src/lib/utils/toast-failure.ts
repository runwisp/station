import { alreadyReported } from "@runwisp/station-common";
import { toast } from "@runwisp/ui/utils/toast.svelte.js";
import { extractErrorMessage } from "@runwisp/ui/utils/error.js";

/**
 * Toasts a failed action, unless the API client already toasted this
 * failure: one failure shows one toast.
 */
export function toastFailure(err: unknown, fallback: string): void {
    if (!alreadyReported(err)) toast.error(extractErrorMessage(err, fallback));
}
