import { attachBeforeUnloadGuard, attachNavigationGuard } from "./navigation-guard.js";
import { isSaveShortcut } from "./keyboard.js";
import { formatSavedSince } from "./save-indicator.js";

interface SaveShortcutOptions {
    hasUnsavedChanges: boolean;
    isSaving: boolean;
    onSave: () => Promise<void> | void;
}

export class UnsavedEditController {
    leaveGuardModalOpen = $state(false);
    pendingNavigationHref = $state<string | null>(null);
    allowLeaving = $state(false);
    private lastSavedAt = $state<number | null>(null);
    private saveIndicatorNow = $state(Date.now());

    constructor() {
        $effect(() => {
            if (!this.leaveGuardModalOpen && this.pendingNavigationHref) {
                this.pendingNavigationHref = null;
            }
        });
    }

    shouldBlockNavigation(hasUnsavedChanges: boolean): boolean {
        return hasUnsavedChanges && !this.allowLeaving;
    }

    getSaveIndicatorLabel(hasUnsavedChanges: boolean): string {
        if (hasUnsavedChanges) return "Unsaved changes";
        if (!this.lastSavedAt) return "All changes saved";
        return `All changes saved - Saved ${formatSavedSince(this.lastSavedAt, this.saveIndicatorNow)}`;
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
        const intervalId = window.setInterval(() => {
            this.saveIndicatorNow = Date.now();
        }, 15000);

        return () => {
            stopBeforeUnloadGuard();
            stopNavigationGuard();
            window.clearInterval(intervalId);
        };
    }

    resetForLoadedEntity(): void {
        this.leaveGuardModalOpen = false;
        this.pendingNavigationHref = null;
        this.allowLeaving = false;
        this.lastSavedAt = null;
    }

    markSaved(): void {
        this.allowLeaving = false;
        this.lastSavedAt = Date.now();
    }
}
