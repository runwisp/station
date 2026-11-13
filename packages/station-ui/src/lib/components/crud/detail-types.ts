export interface DetailPageConfig<TEntity, TForm, TSections extends string = never> {
    entityKey: string;
    draftKeyPrefix: string;

    pickFormFields: (entity: TEntity) => TForm;
    createSnapshot: (form: TForm) => string;
    createDraftPayload?: (
        entityId: string,
        form: TForm,
    ) => { version: number; entityId: string; updatedAt: number; form: TForm };
    isDraftPayload: (value: unknown, entityId: string) => value is { form: TForm };

    sectionSnapshots?: Record<TSections, (form: TForm) => string>;
}

export interface DetailPageSaveResult {
    success: boolean;
    error?: string;
}
