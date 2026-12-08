<script lang="ts">
    import { Alert, Link } from "@runwisp/ui";
    import { apiClient } from "#lib/api/client.js";
    import { DAY_MS } from "@runwisp/station-common";
    import type { components } from "#lib/api/schema.js";

    type License = components["schemas"]["LicenseOutputBody"];

    // A newer release the update check found; absent when none is out, it
    // isn't known yet, or the check is off.
    let { latestVersion }: { latestVersion?: string } = $props();

    // Rendered only for org admins (org.manage.settings), whom GET /license serves.
    let license = $state<License | null>(null);

    $effect(() => {
        apiClient
            .GET("/api/v1/license")
            .then(({ data }) => (license = data ?? null))
            // The banner is advisory: a failed read just doesn't show it.
            .catch(() => {});
    });

    const date = (iso?: string) => (iso ? new Date(iso).toLocaleDateString() : "");
    const within = (iso: string | undefined, days: number) =>
        !!iso && new Date(iso).getTime() - Date.now() < days * DAY_MS;
    // Counts, limits and renewal state are only sent to the installation operator.
    let operator = $derived(license?.machines != null && license?.limit != null);
    // A renewal failing for a day or more; a single missed hour isn't news.
    let renewFailing = $derived(!!license?.renewError && within(license.leaseUntil, 6));
    // A month's notice once there is a release to update to; two weeks while
    // none is known, so the key's end still doesn't come as a surprise.
    let earlyAccessEnding = $derived(
        license?.kind === "early_access" &&
            within(license.earlyAccessEndsAt, latestVersion ? 30 : 14),
    );
    // A paid key (Early Access has its own notice above) two weeks before it ends.
    let paidExpiring = $derived(
        !!license?.kind &&
            !["community", "early_access"].includes(license.kind) &&
            within(license.expiresAt, 14),
    );
</script>

{#if license?.over && operator}
    <Alert
        variant="info"
        title="More machines than the license covers"
        class="m-4 mb-0 md:m-6 md:mb-0"
    >
        {license.machines} machines counted (95th percentile of hourly samples over 30 days), {license.connectedNow ??
            0} connected now; the license is sized for {license.limit}. Nothing is refused; adjust
        the license when it renews.
        <Link href="/station">Open the Station page</Link>
    </Alert>
{:else if renewFailing}
    <Alert variant="warning" title="The license can't be renewed" class="m-4 mb-0 md:m-6 md:mb-0">
        {license?.renewError}. Nothing changes yet: the license stays valid until {date(
            license?.leaseUntil,
        )}, and the Station keeps trying every hour.
        <Link href="/station">Open the Station page</Link>
    </Alert>
{:else if earlyAccessEnding}
    <Alert variant="info" title="Time to update" class="m-4 mb-0 md:m-6 md:mb-0">
        The Early Access key covers this release until {date(license?.earlyAccessEndsAt)}. Update to
        {latestVersion ?? "the latest release"} and it carries on. If you don't, nothing stops: the Station
        goes back to Community, and the audit log, custom roles and enterprise single sign-on wait for
        a key.
        <Link href="https://github.com/runwisp/station/releases/latest" external
            >{latestVersion ? `Get ${latestVersion}` : "Releases"}</Link
        >
    </Alert>
{:else if paidExpiring}
    <Alert variant="warning" title="The license key is expiring" class="m-4 mb-0 md:m-6 md:mb-0">
        Your license key expires on {date(license?.expiresAt)}. Renew it before then; after that the
        Station goes back to Community.
        <Link href="/station">Open the Station page</Link>
    </Alert>
{/if}
