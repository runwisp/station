<script lang="ts">
    import { Button, Checkbox, FormField, Input, Modal, Select } from "@runwisp/ui";
    import { Plus, Trash } from "@lucide/svelte";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { ApiError, toastError } from "#lib/api/errors.js";
    import {
        createNotifier,
        testNotifier,
        updateNotifier,
        type NotifierDTO,
        type NotifierInput,
        type NotifierType,
    } from "#lib/api/notifications.js";
    import {
        CHANNEL_SPECS,
        channelSpec,
        type ChannelField,
        type ChannelSpec,
    } from "#lib/notifications/catalog.js";

    interface Props {
        open: boolean;
        orgId: string;
        notifier?: NotifierDTO | null;
        /** The station offers the sendmail channel (RUNWISP_NOTIFY_SENDMAIL_PATH). */
        sendmailEnabled: boolean;
        onSaved: () => void;
    }

    let { open = $bindable(), orgId, notifier = null, sendmailEnabled, onSaved }: Props = $props();

    let isEdit = $derived(!!notifier);

    let type = $state<NotifierType>("inapp");
    let displayName = $state("");
    let enabled = $state(true);
    // Flat field map (config ∪ secret) keyed by field key. Secrets left blank on
    // edit preserve the stored value.
    let fields = $state<Record<string, string>>({});
    // Webhook custom headers as a name/value list, persisted under header.<Name>.
    // Values are secret: a stored header comes back by name only, and a blank
    // value keeps what is stored.
    let headers = $state<{ name: string; value: string; stored: boolean }[]>([]);
    let saving = $state(false);
    let testing = $state(false);
    // The station's refusal of the URL (not http(s), or a private address),
    // shown on the URL field itself.
    let urlError = $state("");

    // Sendmail only where the station offers it; an existing one stays nameable.
    let typeOptions = $derived(
        CHANNEL_SPECS.filter(
            (s) => s.type !== "sendmail" || sendmailEnabled || notifier?.type === "sendmail",
        ).map((s) => ({ value: s.type, label: s.label })),
    );

    // Channels that commonly point at a server on the operator's own network.
    const selfHostedTypes: NotifierType[] = ["webhook", "ntfy", "gotify"];

    let spec = $derived(channelSpec(type));
    let urlKey = $derived(
        spec?.fields.find((f) => f.key === "url" || f.key === "webhook_url")?.key,
    );

    // Reset the form whenever the modal opens (create) or a different notifier
    // is passed in (edit). Keyed on `open` so a reopen always re-seeds.
    $effect(() => {
        if (!open) return;
        urlError = "";
        if (notifier) {
            type = notifier.type as NotifierType;
            displayName = notifier.displayName;
            enabled = notifier.enabled;
            fields = { ...notifier.config };
            headers = (notifier.secretKeys ?? [])
                .filter((k) => k.startsWith("header."))
                .map((k) => ({ name: k.slice("header.".length), value: "", stored: true }));
        } else {
            // Every org already has its In-app channel; a new one is external.
            type = (typeOptions.find((o) => o.value !== "inapp")?.value ?? "inapp") as NotifierType;
            displayName = "";
            enabled = true;
            fields = {};
            headers = [];
        }
    });

    function secretConfigured(field: ChannelField): boolean {
        return (
            !!notifier && field.secret === true && (notifier.secretKeys ?? []).includes(field.key)
        );
    }

    function addHeader() {
        headers = [...headers, { name: "", value: "", stored: false }];
    }

    function removeHeader(i: number) {
        headers = headers.filter((_, idx) => idx !== i);
    }

    // Webhook custom headers ride along as header.<Name> secrets. Every kept
    // header is sent, blank or not, since the list replaces the stored one.
    function headerSecrets(): Record<string, string> {
        if (type !== "webhook") return {};
        const out: Record<string, string> = {};
        for (const h of headers) {
            const name = h.name.trim();
            if (name) out[`header.${name}`] = h.value;
        }
        return out;
    }

    // Split the flat field map into the API's config/secrets shape per the
    // channel spec. Blank secret fields are omitted (preserves the stored one).
    function buildConfigSecrets(s: ChannelSpec): {
        config: Record<string, string>;
        secrets: Record<string, string>;
    } {
        const config: Record<string, string> = {};
        const secrets: Record<string, string> = headerSecrets();
        for (const f of s.fields) {
            const val = (fields[f.key] ?? "").trim();
            if (!val) continue;
            if (f.secret) secrets[f.key] = val;
            else config[f.key] = val;
        }
        return { config, secrets };
    }

    // notifymgmt's URL refusals: "<label> must be an http:// or https:// URL"
    // and "<label> points at a private address. Set ...".
    function isURLError(detail: string): boolean {
        return detail.includes("private address") || detail.includes("http:// or https://");
    }

    // Sends through the saved settings, not unsaved edits in the form.
    async function sendTest(n: NotifierDTO) {
        testing = true;
        try {
            await testNotifier(orgId, n.id);
            toast.success(`Test sent to ${n.displayName}.`);
        } catch (err) {
            toastError(err, `Test delivery to ${n.displayName} failed.`);
        } finally {
            testing = false;
        }
    }

    // The inputs carry `required`, so the browser stops the submit and points
    // at the first empty field before this runs.
    async function save(e: SubmitEvent) {
        e.preventDefault();
        const s = spec;
        if (!s) return;
        const { config, secrets } = buildConfigSecrets(s);
        const input: NotifierInput = {
            type,
            displayName: displayName.trim(),
            enabled,
            config,
            secrets,
        };
        saving = true;
        try {
            if (notifier) {
                await updateNotifier(orgId, notifier.id, input);
                toast.success("Channel updated.");
            } else {
                const created = await createNotifier(orgId, input);
                toast.success(
                    "Channel created. Add a rule on the Rules tab to send events to it.",
                    { action: { label: "Send test", onClick: () => void sendTest(created) } },
                );
            }
            open = false;
            onSaved();
        } catch (err) {
            if (urlKey && err instanceof ApiError && err.status === 422 && isURLError(err.detail)) {
                urlError = err.detail;
            } else {
                toastError(err, "Couldn't save the channel.");
            }
        } finally {
            saving = false;
        }
    }
</script>

<Modal bind:open title={isEdit ? "Edit channel" : "Add channel"} size="lg">
    <!-- A form, so Enter saves and required fields are checked in the browser.
         The footer's Save button submits it through form=. -->
    <form id="notifier-form" class="space-y-4" onsubmit={save}>
        <FormField label="Channel type" required>
            <Select
                value={type}
                options={typeOptions}
                disabled={isEdit}
                onchange={(v) => (type = v as NotifierType)}
            />
        </FormField>
        {#if spec}
            <p class="-mt-2 text-xs text-on-surface-muted">{spec.description}</p>
        {/if}
        {#if selfHostedTypes.includes(type)}
            <p class="text-xs text-on-surface-muted">
                The station sends these itself, so use an address the station can reach. Private
                addresses (<code>localhost</code>, which is the station's own machine, and LAN
                addresses) are refused unless the station sets
                <code>RUNWISP_NOTIFY_ALLOW_PRIVATE=true</code>.
            </p>
        {/if}

        <FormField label="Name" required id="notifier-name">
            <Input
                id="notifier-name"
                bind:value={displayName}
                placeholder="e.g. Ops Slack"
                required
            />
        </FormField>

        {#if spec}
            {#each spec.fields as field (field.key)}
                <FormField
                    label={field.label}
                    required={field.required}
                    hint={field.help}
                    error={field.key === urlKey ? urlError || undefined : undefined}
                    id="notifier-{field.key}"
                >
                    {#if field.options}
                        <Select
                            value={fields[field.key] ?? ""}
                            options={field.options}
                            onchange={(v) => (fields[field.key] = v as string)}
                        />
                    {:else}
                        <Input
                            id="notifier-{field.key}"
                            bind:value={fields[field.key]}
                            oninput={field.key === urlKey ? () => (urlError = "") : undefined}
                            type={field.secret ? "password" : "text"}
                            required={field.required && !secretConfigured(field)}
                            placeholder={secretConfigured(field)
                                ? "•••••••• (leave blank to keep)"
                                : (field.placeholder ?? "")}
                            autocomplete="off"
                        />
                    {/if}
                </FormField>
            {/each}
        {/if}

        {#if type === "webhook"}
            <div class="space-y-2">
                <div class="flex items-center justify-between">
                    <span class="text-sm font-medium text-on-surface">Custom headers</span>
                    <button
                        type="button"
                        class="flex items-center gap-1 text-xs text-on-surface-muted hover:text-on-surface"
                        onclick={addHeader}
                    >
                        <Plus size={13} /> Add header
                    </button>
                </div>
                <p class="text-xs text-on-surface-muted">
                    Sent with every request. Values are stored encrypted and never shown again.
                </p>
                {#each headers as header, i (i)}
                    <div class="flex items-center gap-2">
                        <label for="header-name-{i}" class="sr-only">Header {i + 1} name</label>
                        <Input
                            id="header-name-{i}"
                            bind:value={header.name}
                            placeholder="Header-Name"
                            disabled={header.stored}
                            class="flex-1"
                        />
                        <label for="header-value-{i}" class="sr-only">Header {i + 1} value</label>
                        <Input
                            id="header-value-{i}"
                            bind:value={header.value}
                            placeholder={header.stored ? "unchanged" : "value"}
                            class="flex-1"
                        />
                        <button
                            type="button"
                            class="flex h-9 w-9 shrink-0 items-center justify-center rounded-[3px] text-on-surface-faint hover:text-danger-soft-text hover:bevel-danger-soft-text"
                            onclick={() => removeHeader(i)}
                            aria-label="Remove header"
                        >
                            <Trash size={15} />
                        </button>
                    </div>
                {/each}
            </div>
        {/if}

        <Checkbox bind:checked={enabled} label="Enabled" />
    </form>

    {#snippet footer()}
        <div class="flex justify-end gap-2">
            {#if notifier && notifier.type !== "inapp"}
                <Button
                    type="button"
                    variant="ghost"
                    class="mr-auto"
                    title="Sends with the saved settings"
                    onclick={() => notifier && sendTest(notifier)}
                    disabled={testing || saving}>{testing ? "Sending…" : "Send test"}</Button
                >
            {/if}
            <Button
                type="button"
                variant="secondary"
                onclick={() => (open = false)}
                disabled={saving}>Cancel</Button
            >
            <Button type="submit" form="notifier-form" variant="primary" disabled={saving}>
                {saving ? "Saving…" : isEdit ? "Save changes" : "Create channel"}
            </Button>
        </div>
    {/snippet}
</Modal>
