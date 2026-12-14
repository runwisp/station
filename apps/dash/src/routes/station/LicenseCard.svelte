<script lang="ts">
    import { apiClient } from "#lib/api/client.js";
    import type { components } from "#lib/api/schema.js";
    import { toastError, unwrap } from "#lib/api/errors.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { Alert, AlertDialog, Button, Card, Input, Link } from "@runwisp/ui";
    import { formatCalendarDate } from "@runwisp/ui/utils/format.js";

    type License = components["schemas"]["InstanceLicenseDTO"];

    let {
        license = $bindable(),
        email,
        name,
    }: { license: License; email: string; name: string } = $props();

    const KIND: Record<string, string> = {
        community: "Community",
        early_access: "Early Access",
        pro: "Pro",
        trial: "Trial",
        noncommercial: "Non-commercial",
        enterprise: "Enterprise",
        pioneer: "Pioneer",
    };
    const date = (iso?: string) => (iso ? formatCalendarDate(iso) : "—");
    const of = (n: number, limit: number) => (limit === 0 ? `${n}` : `${n} of ${limit}`);

    let rows = $derived([
        ["Kind", KIND[license.kind] ?? license.kind],
        ...(license.licensee ? [["Licensee", license.licensee]] : []),
        // A Pioneer key carries a placeholder end date far in the future.
        ...(license.expiresAt && license.kind !== "pioneer"
            ? [["Expires", date(license.expiresAt)]]
            : []),
        ...(license.earlyAccessEndsAt
            ? [
                  [
                      "Covers this release until",
                      `${date(license.earlyAccessEndsAt)}; updating carries it on`,
                  ],
              ]
            : []),
        [
            "Machines",
            `${license.connectedNow} connected now · ${of(license.machines, license.limit)} counted`,
            "95th percentile of hourly samples over 30 days",
        ],
        ...(license.online && license.leaseUntil
            ? [["Renewed", `${date(license.renewedAt)}, valid until ${date(license.leaseUntil)}`]]
            : []),
    ]);

    let busy = $state(false);
    let key = $state("");
    let removeOpen = $state(false);

    async function change(run: () => Promise<License>, done: string) {
        busy = true;
        try {
            license = await run();
            toast.success(done);
            return true;
        } catch (err) {
            toastError(err, "Couldn't change the license key.");
            return false;
        } finally {
            busy = false;
        }
    }

    const setKey = (k: string) =>
        change(
            async () => unwrap(await apiClient.PUT("/api/v1/license/key", { body: { key: k } })),
            k ? "License key set" : "License key removed",
        );

    async function submitKey(e: SubmitEvent) {
        e.preventDefault();
        if (await setKey(key.trim())) key = "";
    }

    const move = () =>
        change(
            async () => unwrap(await apiClient.POST("/api/v1/license/move")),
            "License moved to this station",
        );

    // The free Early Access key comes from the license server's own page (it has the
    // email check and the captcha), opened as a popup. It posts the key back
    // here, and the key is set like a pasted one.
    let waiting = $state(false);

    function getEarlyAccessKey() {
        const server = new URL(license.server!);
        const query = new URLSearchParams({ return: location.origin, email, name });
        const url = `${server.origin}/?${query}`;
        const popup = window.open(url, "runwisp-early-access-key", "popup,width=520,height=720");
        if (!popup) {
            toast.error("Allow popups for this page to get an Early Access key.");
            return;
        }
        waiting = true;
        const onMessage = async (e: MessageEvent) => {
            if (e.origin !== server.origin || typeof e.data?.runwispLicenseKey !== "string") return;
            stop();
            await setKey(e.data.runwispLicenseKey);
        };
        const closed = setInterval(() => popup.closed && stop(), 1000);
        function stop() {
            window.removeEventListener("message", onMessage);
            clearInterval(closed);
            waiting = false;
        }
        window.addEventListener("message", onMessage);
    }
</script>

<Card padding="lg">
    <h2 class="mb-4 text-sm font-semibold text-on-surface">License</h2>
    <dl class="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2 text-sm">
        {#each rows as [label, value, hint] (label)}
            <dt class="text-on-surface-muted">{label}</dt>
            <dd class="text-on-surface">
                <span class={hint && "cursor-help underline decoration-dotted"} title={hint}
                    >{value}</span
                >
            </dd>
        {/each}
    </dl>
    {#if license.kind === "community"}
        <p class="mt-4 text-sm text-on-surface-muted">
            No limit on machines or people. A license adds the audit log, custom roles, per-member
            permissions and single sign-on (Entra ID, Okta and the like).
        </p>
    {:else if license.over}
        <p class="mt-4 text-sm text-on-surface-muted">
            More machines are connected than the license is sized for. Nothing is refused; adjust
            the license when it renews.
        </p>
    {/if}

    {#if license.inUseElsewhere}
        <Alert variant="warning" title="This key is in use on another station" class="mt-4">
            {license.renewError}. Moving it here makes the other station fall back to Community on
            its next renewal.
            <div class="mt-2">
                <Button size="sm" variant="primary" loading={busy} onclick={move}>
                    Move license here
                </Button>
            </div>
        </Alert>
    {:else if license.renewError}
        <Alert variant="warning" title="The license couldn't be renewed" class="mt-4">
            {license.renewError}.
            {#if license.leaseUntil}
                The license stays valid until {date(license.leaseUntil)}; the station keeps trying
                every hour.
            {/if}
        </Alert>
    {/if}

    {#if license.keySource === "env"}
        <p class="mt-4 text-sm text-on-surface-muted">
            The key is set in <code>RUNWISP_LICENSE_KEY</code>; change it there.
        </p>
    {:else}
        <form class="mt-4 flex items-end gap-2" onsubmit={submitKey}>
            <Input
                class="flex-1"
                label="License key"
                bind:value={key}
                placeholder={license.keySource ? "Replace the current key" : "rwlic_..."}
                autocomplete="off"
            />
            <Button type="submit" loading={busy} disabled={!key.trim()}>Set</Button>
        </form>
        <div class="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
            {#if license.server && license.kind === "community"}
                <Button variant="primary" size="sm" loading={waiting} onclick={getEarlyAccessKey}>
                    Get a free Early Access key
                </Button>
            {/if}
            {#if license.keySource === "settings"}
                <Button
                    variant="ghost"
                    size="sm"
                    loading={busy}
                    onclick={() => (removeOpen = true)}
                >
                    Remove the key
                </Button>
            {/if}
            <Link href="https://runwisp.com/licensing" external>About licensing</Link>
        </div>
        <AlertDialog
            bind:open={removeOpen}
            title="Remove the license key?"
            confirmLabel="Remove the key"
            onConfirm={async () => {
                await setKey("");
            }}
        >
            <p class="text-on-surface-muted">
                The station falls back to Community, in every organization: single sign-on pauses,
                the audit log stops recording, and custom roles and per-member permissions can no
                longer be changed.
            </p>
        </AlertDialog>
    {/if}
</Card>
