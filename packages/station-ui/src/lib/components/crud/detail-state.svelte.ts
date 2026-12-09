import { alreadyReported } from "@runwisp/station-common";
import { readDraft, removeDraft, writeDraft } from "../../utils/draft.js";
import { UnsavedEditController } from "../../utils/unsaved-edit-controller.svelte.js";
import { toast } from "@runwisp/ui/utils/toast.svelte.js";
import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
import { createDraftPayload as defaultCreateDraftPayload } from "../../utils/detail-state.js";
import type { DetailPageConfig, DetailPageSaveResult } from "./detail-types.js";

export class DetailPageState<
    TEntity,
    TForm extends Record<string, unknown>,
    TSections extends string = never,
> {
    private config: DetailPageConfig<TEntity, TForm, TSections>;
    private entityId = $state<string>("");
    private lastEntityId = $state<string | null>(null);

    form = $state<TForm>({} as TForm);
    /** False until loadEntity fills the form; until then its fields are undefined. */
    get loaded(): boolean {
        return this.entityId !== "";
    }
    baselineSnapshot = $state("");
    sectionBaselines = $state<Record<string, string>>({});
    isSaving = $state(false);

    private editController: UnsavedEditController;
    private draftTimeoutId: ReturnType<typeof setTimeout> | null = null;

    currentSnapshot = $derived.by(() => this.config.createSnapshot(this.form));

    hasUnsavedChanges = $derived.by(() => this.currentSnapshot !== this.baselineSnapshot);

    shouldBlockNavigation = $derived.by(() =>
        this.editController.shouldBlockNavigation(this.hasUnsavedChanges),
    );

    saveIndicatorLabel = $derived.by(() =>
        this.editController.getSaveIndicatorLabel(this.hasUnsavedChanges),
    );

    leaveGuardModalOpen = $state(false);

    constructor(config: DetailPageConfig<TEntity, TForm, TSections>) {
        this.config = {
            createDraftPayload: defaultCreateDraftPayload,
            ...config,
        };
        this.editController = new UnsavedEditController();

        $effect(() => {
            this.leaveGuardModalOpen = this.editController.leaveGuardModalOpen;
        });

        $effect(() => {
            this.editController.leaveGuardModalOpen = this.leaveGuardModalOpen;
        });
    }

    getSectionDirty(section: TSections): boolean {
        if (!this.config.sectionSnapshots?.[section]) return false;
        const snapshot = this.config.sectionSnapshots[section](this.form);
        return snapshot !== (this.sectionBaselines[section] ?? "");
    }

    loadEntity(entity: TEntity, entityId: string): void {
        if (this.lastEntityId === entityId) return;
        this.lastEntityId = entityId;
        this.entityId = entityId;

        const initialForm = this.config.pickFormFields(entity);
        const initialSnapshot = this.config.createSnapshot(initialForm);

        this.form = initialForm;
        this.baselineSnapshot = initialSnapshot;
        this.sectionBaselines = {};

        if (this.config.sectionSnapshots) {
            for (const section of this.sectionKeys()) {
                this.sectionBaselines[section] = this.config.sectionSnapshots[section](initialForm);
            }
        }

        this.editController.resetForLoadedEntity();

        if (entityId) {
            this.tryRestoreDraft(entityId, initialSnapshot);
        }
    }

    /**
     * Takes `keys` from a fresh server copy of the entity into the form and
     * makes that copy the saved baseline, so a change made server-side (an
     * override reset) shows without discarding the user's other edits.
     */
    adoptFields(entity: TEntity, keys: readonly string[]): void {
        const fresh = this.config.pickFormFields(entity);
        const form = this.form as Record<string, unknown>;
        for (const key of keys) {
            if (key in fresh) form[key] = fresh[key];
        }
        this.baselineSnapshot = this.config.createSnapshot(fresh);
        if (this.config.sectionSnapshots) {
            for (const section of this.sectionKeys()) {
                this.sectionBaselines[section] = this.config.sectionSnapshots[section](fresh);
            }
        }
    }

    private tryRestoreDraft(entityId: string, initialSnapshot: string): void {
        const draftKey = `${this.config.draftKeyPrefix}:${entityId}`;
        const draft = readDraft(draftKey);

        if (!this.config.isDraftPayload(draft, entityId)) return;

        const draftForm = draft.form;
        const restoredSnapshot = this.config.createSnapshot(draftForm);

        if (restoredSnapshot === initialSnapshot) {
            removeDraft(draftKey);
            return;
        }

        this.form = draftForm;
        toast.success("Restored local draft");
    }

    private persistDraft(): void {
        if (!this.entityId) return;

        if (this.draftTimeoutId) {
            clearTimeout(this.draftTimeoutId);
        }

        this.draftTimeoutId = setTimeout(() => {
            const draftKey = `${this.config.draftKeyPrefix}:${this.entityId}`;

            if (!this.hasUnsavedChanges) {
                removeDraft(draftKey);
                return;
            }

            const payloadFactory = this.config.createDraftPayload ?? defaultCreateDraftPayload;
            const payload = payloadFactory(this.entityId, this.form);
            writeDraft(draftKey, payload);
        }, 250);
    }

    private updateBaselines(): void {
        this.baselineSnapshot = this.currentSnapshot;

        if (this.config.sectionSnapshots) {
            for (const section of this.sectionKeys()) {
                this.sectionBaselines[section] = this.config.sectionSnapshots[section](this.form);
            }
        }
    }

    private sectionKeys(): TSections[] {
        if (!this.config.sectionSnapshots) return [];
        return Object.keys(this.config.sectionSnapshots) as TSections[];
    }

    async handleSave(
        onSave: () => Promise<DetailPageSaveResult>,
        onSuccess?: () => void,
    ): Promise<boolean> {
        if (!this.hasUnsavedChanges || this.isSaving) return false;

        this.isSaving = true;

        try {
            const result = await onSave();

            if (result.success) {
                this.updateBaselines();
                this.editController.markSaved();

                if (this.entityId) {
                    removeDraft(`${this.config.draftKeyPrefix}:${this.entityId}`);
                }

                toast.success("Changes saved");
                onSuccess?.();
                return true;
            } else {
                toast.error(result.error || "Failed to save changes");
                return false;
            }
        } catch (err) {
            // A thrown error the API client already toasted needs no second toast.
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Failed to save changes"));
            return false;
        } finally {
            this.isSaving = false;
        }
    }

    /** dirty: what has unsaved edits, when the page keeps more than this form. */
    handleWindowKeydown(
        event: KeyboardEvent,
        onSave: () => void,
        dirty = this.hasUnsavedChanges,
    ): void {
        this.editController.handleWindowKeydown(event, {
            hasUnsavedChanges: dirty,
            isSaving: this.isSaving,
            onSave,
        });
    }

    /** dirty: as for handleWindowKeydown. */
    attachNavigationProtection(dirty = () => this.hasUnsavedChanges): () => void {
        return this.editController.attachNavigationProtection(() =>
            this.editController.shouldBlockNavigation(dirty()),
        );
    }

    cancelLeaveNavigation(): void {
        this.editController.cancelLeaveNavigation();
    }

    confirmLeaveNavigation(): void {
        this.editController.confirmLeaveNavigation();
    }

    $effect_persistDraft(): void {
        $effect(() => {
            if (!this.entityId) return;

            this.persistDraft();
        });
    }
}
