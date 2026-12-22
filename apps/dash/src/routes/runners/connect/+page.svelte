<script lang="ts">
    import { beforeNavigate, goto } from "$app/navigation";
    import { AlertDialog, PageContainer } from "@runwisp/ui";
    import { apiClient } from "#lib/api/client.js";
    import { unwrap } from "#lib/api/errors.js";
    import { EntityDetailHeader, RunnerConnectWizard } from "@runwisp/station-ui";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import { page } from "$app/state";

    let user = $derived(page.data.user);
    // Set once the runner exists, so a retry after a failed token request only
    // retries the token instead of failing on "runner already exists".
    let createdRunnerId = "";
    let connected = $state(false);
    let tokenIssued = $state(false);
    // From the runner once it has connected: whether it runs Station tasks,
    // and how many runwisp.toml tasks it synced.
    let stationDispatch = $state<boolean | null>(null);
    let tomlTaskCount = $state(0);

    // Watch for the new runner's first connection so the wizard can confirm it
    // and offer the next step. Polls only while this page waits on one runner,
    // and stops as soon as it connects.
    $effect(() => {
        const orgId = user?.activeOrgId;
        if (!orgId || !tokenIssued || connected) return;
        const runnerId = createdRunnerId;
        // The live registry is in memory, so this poll never touches the database.
        const id = setInterval(async () => {
            const res = await apiClient
                .GET("/api/v1/orgs/{orgId}/runners/{runnerId}/connections/live", {
                    params: { path: { orgId, runnerId } },
                })
                .catch(() => null);
            if (res?.data?.connections?.length) connected = true;
        }, 3000);
        return () => clearInterval(id);
    });

    // The task sync lands a moment after the connection, so read the runner a
    // few times after it connects rather than once.
    $effect(() => {
        const orgId = user?.activeOrgId;
        if (!orgId || !connected) return;
        const runnerId = createdRunnerId;
        let tries = 0;
        const read = async () => {
            const res = await apiClient
                .GET("/api/v1/orgs/{orgId}/runners/{runnerId}", {
                    params: { path: { orgId, runnerId } },
                })
                .catch(() => null);
            const r = res?.data?.runner;
            if (!r) return;
            stationDispatch = r.stationDispatch ?? null;
            tomlTaskCount = r.taskNames?.length ?? 0;
        };
        void read();
        const id = setInterval(() => {
            if (++tries >= 4) clearInterval(id);
            void read();
        }, 3000);
        return () => clearInterval(id);
    });

    async function handleSubmit(data: { id: string; concurrencyLimit: number | null }) {
        if (!user?.activeOrgId) throw new Error("No active org");
        const orgId = user.activeOrgId;

        if (createdRunnerId !== data.id) {
            const runnerRes = unwrap(
                await apiClient.POST("/api/v1/orgs/{orgId}/runners", {
                    params: { path: { orgId } },
                    body: {
                        id: data.id,
                        concurrencyLimit: data.concurrencyLimit ?? undefined,
                    },
                }),
            );
            createdRunnerId = runnerRes.runner.id;
        }

        const tokenRes = unwrap(
            await apiClient.POST("/api/v1/orgs/{orgId}/runners/{runnerId}/tokens", {
                params: { path: { orgId, runnerId: createdRunnerId } },
                body: {},
            }),
        );

        tokenIssued = true;
        return { token: tokenRes.token, expiresAt: tokenRes.expiresAt };
    }

    // "Connect another" starts over: the next runner isn't connected yet.
    function handleReset() {
        createdRunnerId = "";
        connected = false;
        tokenIssued = false;
        stationDispatch = null;
        tomlTaskCount = 0;
    }

    // The token shows only once: leaving before the runner connects loses it,
    // so ask first. Done is a deliberate exit and isn't asked about.
    let leaveTo: URL | null = null;
    let leaveOpen = $state(false);
    let leaving = false;
    beforeNavigate((nav) => {
        if (leaving || !tokenIssued || connected) return;
        // A reload or closing the tab gets the browser's own prompt.
        nav.cancel();
        if (nav.type !== "leave" && nav.to) {
            leaveTo = nav.to.url;
            leaveOpen = true;
        }
    });
    function leave(to: URL | string) {
        leaving = true;
        void goto(to);
    }

    function handleFinish() {
        leave(`/runners/${createdRunnerId}`);
    }

    function handleCancel() {
        goto("/runners");
    }
</script>

<RequireOrg {user}>
    <PageContainer class="space-y-5">
        <EntityDetailHeader
            title="Connect a new runner"
            id=""
            breadcrumbItems={[{ label: "Runners", href: "/runners" }, { label: "Connect runner" }]}
        />
        <RunnerConnectWizard
            onSubmit={handleSubmit}
            onFinish={handleFinish}
            onCancel={handleCancel}
            onReset={handleReset}
            {connected}
            {stationDispatch}
            {tomlTaskCount}
            stationUrl={user?.instance.publicUrl}
        />
    </PageContainer>
</RequireOrg>

<AlertDialog
    bind:open={leaveOpen}
    title="Leave before the runner connects?"
    description="The token is shown only once. If you haven't copied it, you'll need to generate a new one on the runner's page."
    confirmLabel="Leave"
    cancelLabel="Stay"
    confirmVariant="danger"
    onConfirm={() => {
        if (leaveTo) leave(leaveTo);
    }}
/>
