import { attachBeforeUnloadGuard, attachNavigationGuard } from "./navigation-guard.js";
import { isSaveShortcut } from "./keyboard.js";

interface SaveShortcutOptions {
    hasUnsavedChanges: boolean;
    isSaving: boolean;
    onSave: () => Promise<void> | void;
}

export class UnsavedEditController {
    leaveGuardModalOpen = $state(false);
    pendingNavigationHref = $state<string | null>(null);
    allowLeaving = $state(false);

    /** onLeave runs when the user chose to leave without saving. */
    constructor(private onLeave?: () => void) {
        $effect(() => {
            if (!this.leaveGuardModalOpen && this.pendingNavigationHref) {
                this.pendingNavigationHref = null;
            }
        });
    }

    shouldBlockNavigation(hasUnsavedChanges: boolean): boolean {
        return hasUnsavedChanges && !this.allowLeaving;
    }

    queueLeaveNavigation(href: string): void {
        this.allowLeaving = false;
        this.pendingNavigationHref = href;
        this.leaveGuardModalOpen = true;
    }

    cancelLeaveNavigation(): void {
        this.leaveGuardModalOpen = false;
        this.allowLeaving = false;
        this.pendingNavigationHref = null;
    }

    confirmLeaveNavigation(): void {
        if (!this.pendingNavigationHref) return;

        const href = this.pendingNavigationHref;
        this.leaveGuardModalOpen = false;
        this.allowLeaving = true;
        this.pendingNavigationHref = null;
        this.onLeave?.();
        window.location.assign(href);

        window.setTimeout(() => {
            this.allowLeaving = false;
        }, 1000);
    }

    handleWindowKeydown(event: KeyboardEvent, options: SaveShortcutOptions): void {
        if (!isSaveShortcut(event)) return;

        event.preventDefault();
        if (options.hasUnsavedChanges && !options.isSaving) {
            void options.onSave();
        }
    }

    attachNavigationProtection(isBlocked: () => boolean): () => void {
        const stopBeforeUnloadGuard = attachBeforeUnloadGuard(isBlocked);
        const stopNavigationGuard = attachNavigationGuard({
            isBlocked,
            onBlockedNavigation: (href) => this.queueLeaveNavigation(href),
        });

        return () => {
            stopBeforeUnloadGuard();
            stopNavigationGuard();
        };
    }

    resetForLoadedEntity(): void {
        this.leaveGuardModalOpen = false;
        this.pendingNavigationHref = null;
        this.allowLeaving = false;
    }

    markSaved(): void {
        this.allowLeaving = false;
    }
}
