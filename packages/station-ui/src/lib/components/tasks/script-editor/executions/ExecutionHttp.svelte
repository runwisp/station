<script lang="ts">
    import { Input, Select } from "@runwisp/ui";
    import CodeEditor from "../CodeEditor.svelte";
    import KeyValueCollection from "../KeyValueCollection.svelte";
    import VariableComplete from "../VariableComplete.svelte";
    import type { HttpMethod, TaskHttpBody, TaskHttpExecution } from "../../task-script-schema.js";

    interface Props {
        execution: TaskHttpExecution;
        readonly?: boolean;
        /** Offered as ${NAME} when typing ${ in the URL, a header or the body. */
        variableNames?: { name: string; secret: boolean }[];
    }

    let { execution = $bindable(), readonly = false, variableNames = [] }: Props = $props();

    const method = $derived(execution.method as HttpMethod);
    const bodyKind = $derived((execution.body?.kind ?? "none") as TaskHttpBody["kind"]);

    $effect(() => {
        if (!execution.headers) execution.headers = [];
        if (!execution.body) execution.body = { kind: "none" };

        const safeDefault =
            method === "GET" || method === "HEAD" ? ({ kind: "none" } as TaskHttpBody) : undefined;
        if (safeDefault && execution.body.kind !== "none") execution.body = safeDefault;
    });

    function setBodyKind(kind: TaskHttpBody["kind"]) {
        if (kind === "none") {
            execution.body = { kind: "none" };
            return;
        }
        if (kind === "json") {
            execution.body = { kind: "json", json: "{\n  \n}" };
            return;
        }
        execution.body = { kind: "formData", fields: [{ key: "example", value: "value" }] };
    }
</script>

<VariableComplete names={readonly ? [] : variableNames}>
    <div class="space-y-6">
        <div class="grid grid-cols-1 gap-4 md:grid-cols-3">
            <Select
                label="Method"
                disabled={readonly}
                value={execution.method}
                options={[
                    { value: "GET", label: "GET" },
                    { value: "POST", label: "POST" },
                    { value: "PUT", label: "PUT" },
                    { value: "PATCH", label: "PATCH" },
                    { value: "DELETE", label: "DELETE" },
                    { value: "HEAD", label: "HEAD" },
                    { value: "OPTIONS", label: "OPTIONS" },
                ]}
                onchange={(v) => (execution.method = v as HttpMethod)}
            />
            <div class="md:col-span-2">
                <Input
                    label="URL"
                    placeholder="https://api.example.com/v1/tasks"
                    bind:value={execution.url}
                    disabled={readonly}
                    class="font-mono"
                    hint="Public addresses only: the runner refuses private and loopback hosts."
                />
            </div>
        </div>

        <div class="border-outline bg-surface-raised rounded-[3px] border p-4">
            <KeyValueCollection
                label="Headers"
                bind:value={execution.headers}
                keyPlaceholder="Header"
                valuePlaceholder="value"
                emptyText="No custom headers."
                hint="A repeated header keeps its last value."
                {readonly}
            />
        </div>

        <div class="border-outline bg-surface rounded-[3px] border p-4">
            <div class="flex items-center justify-between gap-3">
                <div>
                    <div class="text-on-surface text-sm font-semibold">Request body</div>
                    <div class="text-on-surface-muted mt-0.5 text-sm">
                        JSON or form fields. GET and HEAD send none.
                    </div>
                </div>
                <Select
                    label=""
                    disabled={readonly || method === "GET" || method === "HEAD"}
                    value={bodyKind}
                    options={[
                        { value: "none", label: "None" },
                        { value: "json", label: "JSON" },
                        { value: "formData", label: "FormData" },
                    ]}
                    onchange={(v) => setBodyKind(v as TaskHttpBody["kind"])}
                />
            </div>

            <div class="mt-4">
                {#if execution.body?.kind === "json"}
                    <CodeEditor
                        bind:value={execution.body.json}
                        language="json"
                        label="JSON body"
                        hint="Sent as-is with Content-Type: application/json, unless a header sets another."
                        {readonly}
                        rows={12}
                    />
                {:else if execution.body?.kind === "formData"}
                    <KeyValueCollection
                        label="Form fields"
                        bind:value={execution.body.fields}
                        keyPlaceholder="field"
                        valuePlaceholder="value"
                        emptyText="No fields."
                        hint="Sent as application/x-www-form-urlencoded. A repeated field keeps its last value."
                        {readonly}
                    />
                {:else}
                    <div
                        class="border-outline-hover bg-surface-raised text-on-surface-muted rounded-[3px] border border-dashed px-4 py-3 text-sm"
                    >
                        No request body.
                    </div>
                {/if}
            </div>
        </div>
    </div>
</VariableComplete>
