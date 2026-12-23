import { toastFailure } from "../../utils/toast-failure.js";
import { readDraft, removeDraft, writeDraft } from "../../utils/draft.js";
import { UnsavedEditController } from "../../utils/unsaved-edit-controller.svelte.js";
import { toast } from "@runwisp/ui/utils/toast.svelte.js";
import { createDraftPayload } from "../../utils/detail-state.js";
import type { DetailPageConfig } from "./detail-types.js";

export class DetailPageState<
    TEntity,
    TForm extends Record<string, unknown>,
    TSections extends string = never,
> {
    private entityId = $state<string>("");

    form = $state<TForm>({} as TForm);
    /** False until loadEntity fills the form; until then its fields are undefined. */
    get loaded(): boolean {
        return this.entityId !== "";
    }
    baselineSnapshot = $state("");
    sectionBaselines = $state<Record<string, string>>({});
    isSaving = $state(false);

    /** Holds back navigation while there are unsaved edits. */
    readonly editController = new UnsavedEditController(() => this.discardDraft());
    /** The saved form, to tell which fields a draft has to keep. */
    private savedForm: TForm = {} as TForm;
    private draftTimeoutId: ReturnType<typeof setTimeout> | null = null;

    currentSnapshot = $derived.by(() => this.config.createSnapshot(this.form));

    hasUnsavedChanges = $derived.by(() => this.currentSnapshot !== this.baselineSnapshot);

    constructor(private config: DetailPageConfig<TEntity, TForm, TSections>) {}

    getSectionDirty(section: TSections): boolean {
        if (!this.config.sectionSnapshots?.[section]) return false;
        const snapshot = this.config.sectionSnapshots[section](this.form);
        return snapshot !== (this.sectionBaselines[section] ?? "");
    }

    loadEntity(entity: TEntity, entityId: string): void {
        if (this.entityId === entityId) return;
        this.entityId = entityId;

        const initialForm = this.config.pickFormFields(entity);
        const initialSnapshot = this.config.createSnapshot(initialForm);

        this.form = initialForm;
        this.setBaselines(initialForm);

        this.editController.resetForLoadedEntity();

        this.tryRestoreDraft(entityId, initialSnapshot);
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
        this.setBaselines(fresh);
    }

    private tryRestoreDraft(entityId: string, initialSnapshot: string): void {
        const draftKey = `${this.config.draftKeyPrefix}:${entityId}`;
        const draft = readDraft(draftKey);

        if (!this.config.isDraftPayload(draft, entityId)) return;

        // A draft holds only the edited fields: the others keep the values
        // saved since.
        const draftForm = { ...this.form, ...draft.form };
        const restoredSnapshot = this.config.createSnapshot(draftForm);

        if (restoredSnapshot === initialSnapshot) {
            removeDraft(draftKey);
            return;
        }

        this.form = draftForm;
        toast.success("Restored local draft");
    }

    private discardDraft(): void {
        if (this.draftTimeoutId) clearTimeout(this.draftTimeoutId);
        if (this.entityId) removeDraft(`${this.config.draftKeyPrefix}:${this.entityId}`);
    }

    private persistDraft(): void {
        if (this.draftTimeoutId) clearTimeout(this.draftTimeoutId);

        this.draftTimeoutId = setTimeout(() => {
            const draftKey = `${this.config.draftKeyPrefix}:${this.entityId}`;

            if (!this.hasUnsavedChanges) {
                removeDraft(draftKey);
                return;
            }

            const toPayload = this.config.createDraftPayload ?? createDraftPayload;
            const draft = toPayload(this.entityId, this.form);
            const edited = Object.entries(draft.form).filter(
                ([key, value]) => JSON.stringify(value) !== JSON.stringify(this.savedForm[key]),
            );
            writeDraft(draftKey, { ...draft, form: Object.fromEntries(edited) });
        }, 250);
    }

    /** Makes `form` what unsaved changes are measured against. */
    private setBaselines(form: TForm): void {
        this.savedForm = $state.snapshot(form) as TForm;
        this.baselineSnapshot = this.config.createSnapshot(form);
        const sections = this.config.sectionSnapshots ?? {};
        for (const [section, snapshot] of Object.entries<(form: TForm) => string>(sections)) {
            this.sectionBaselines[section] = snapshot(form);
        }
    }

    /** onSave throws when the save fails; its error is toasted here. */
    async handleSave(onSave: () => Promise<void>): Promise<boolean> {
        if (!this.hasUnsavedChanges || this.isSaving) return false;

        this.isSaving = true;

        try {
            await onSave();
            this.setBaselines(this.form);
            this.editController.markSaved();
            this.discardDraft();
            return true;
        } catch (err) {
            toastFailure(err, "Failed to save changes");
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

    $effect_persistDraft(): void {
        $effect(() => {
            if (!this.entityId) return;
            // Each edit runs this again; the timer below reads nothing tracked.
            void this.currentSnapshot;

            this.persistDraft();
        });
    }
}
