<!-- Setting check-ins up: pick how the job runs, copy what it needs, and see
     its first ping arrive. ?name= adds a machine to an existing one. -->
<script lang="ts">
    import { onMount, untrack } from "svelte";
    import { page } from "$app/state";
    import {
        Badge,
        Card,
        Input,
        LinkButton,
        PageContainer,
        StatusDot,
        Tabs,
        Textarea,
        TickingNow,
        TimezoneSelect,
    } from "@runwisp/ui";
    import { EntityDetailHeader } from "@runwisp/station-ui";
    import { apiClient } from "#lib/api/client.js";
    import { toastError, unwrapVoid } from "#lib/api/errors.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import CopyCode from "#lib/checkins/CopyCode.svelte";
    import ScheduleField from "#lib/checkins/ScheduleField.svelte";
    import { fetchCheckIns, fetchLatest, fetchPingKey, type Latest } from "#lib/checkins/api.js";
    import { checkInHref, dayTime } from "#lib/checkins/checkins.js";
    import {
        browserZone,
        everyMs,
        formValid,
        fromForm,
        scheduleText,
        toForm,
    } from "#lib/checkins/schedule.js";
    import {
        addPing,
        curlPing,
        parseCrontab,
        pingUrl,
        SETUP_KINDS,
        slug,
        snippet,
        testPing,
        validName,
        type SetupKind,
    } from "#lib/checkins/setup.js";

    let user = $derived(page.data.user);
    let orgId = $derived(user?.activeOrgId ?? "");
    const adding = page.url.searchParams.get("name") ?? "";

    let key = $state("");
    $effect(() => {
        if (!orgId) return;
        fetchPingKey(orgId).then(
            (k) => (key = k.key),
            (err) => toastError(err, "Couldn't load the ping key."),
        );
    });

    let kind = $state<SetupKind>("cron");
    const example = (cron: string) => `${cron} /usr/local/bin/${adding || "nightly-backup"}.sh`;
    let crontab = $state(adding ? example("0 3 * * *") : "");
    // Another machine runs the job at the times the check-in has.
    $effect(() => {
        if (!orgId || !adding) return;
        fetchCheckIns(orgId, { name: [adding] }).then(
            ({ checkIns: [c] }) => {
                if (c?.cron && !everyMs(c.cron) && crontab === example("0 3 * * *"))
                    crontab = example(c.cron);
            },
            () => {}, // only an example
        );
    });
    let renamed = $state<Record<number, string>>({});
    let name = $state(adding);
    // An empty name is an error once it was edited, not before.
    let nameEdited = $state(false);
    let zone = $state(browserZone());
    // Only a crontab says when its jobs run; elsewhere it's chosen here,
    // starting from once a day.
    let form = $state({ ...toForm("@every 24h0m0s", ""), timezone: browserZone() });

    const lines = $derived(kind === "cron" ? parseCrontab(crontab) : []);
    type Job = { line: number; name: string; cron: string; timezone: string };
    const jobs = $derived.by((): Job[] => {
        if (kind !== "cron") return [{ line: 0, name, ...fromForm(form) }];
        const found = lines.flatMap(({ job }, line) =>
            job
                ? [
                      {
                          ...job,
                          line,
                          name: renamed[line] ?? job.name,
                          timezone: job.timezone || zone,
                      },
                  ]
                : [],
        );
        if (!adding) return found;
        const one = found.find((j) => j.name === adding) ?? found[0];
        return one ? [{ ...one, name: adding }] : [];
    });
    const names = $derived(jobs.map((j) => j.name));
    const badLine = $derived(lines.findIndex((l) => l.bad));
    const tabError = $derived(
        badLine >= 0
            ? `Line ${badLine + 1} isn't a crontab line`
            : jobs.length || !crontab.trim()
              ? undefined
              : "No jobs in this crontab",
    );
    function nameError(job: Job): string | undefined {
        if (!job.name) return "Enter a name";
        if (!validName(job.name)) return "Use letters, digits, dots, dashes and underscores";
        return names.indexOf(job.name) !== names.lastIndexOf(job.name)
            ? "Name used twice"
            : undefined;
    }
    const ready = $derived(
        !!key &&
            jobs.length > 0 &&
            jobs.every((j) => !nameError(j)) &&
            (kind === "cron" || !!adding || formValid(form)),
    );

    const urlOf = (n: string) =>
        pingUrl(user?.instance.publicUrl || page.url.origin, key || "…", n || "my-job");

    const parts = $derived(
        lines.map((l, i) => {
            const job = jobs.find((j) => j.line === i);
            return job
                ? addPing(l.raw, curlPing(urlOf(job.name)))
                : { before: l.raw, added: "", after: "" };
        }),
    );
    const code = $derived(
        kind === "cron"
            ? {
                  where: "Put it back with crontab -e",
                  code: parts.map((p) => p.before + p.added + p.after).join("\n"),
              }
            : snippet(kind, urlOf(name), name || "my-job"),
    );
    const test = $derived(testPing(kind, urlOf, names));

    // Copying is what saves the check-ins; editing anything after it needs
    // another copy. before: their last pings then, so only a new one counts.
    const signature = $derived(JSON.stringify([kind, jobs]));
    let copiedFor = $state("");
    const copied = $derived(copiedFor === signature);
    let before = $state<Map<string, Latest>>(new Map());
    let latest = $state<Map<string, Latest>>(new Map());

    // Which of the names exist already, a moment after the last keystroke.
    $effect(() => {
        const ask = names.filter(validName);
        if (!orgId || copied || ask.length === 0) return;
        const t = setTimeout(() => {
            fetchLatest(orgId, ask).then(
                (m) => (before = latest = m),
                () => {}, // only a hint: saving reports what matters
            );
        }, 250);
        return () => clearTimeout(t);
    });

    async function save() {
        if (copied || !ready) return;
        const sig = signature;
        const checkIns = jobs.map((j) => ({
            name: j.name,
            cron: j.cron || undefined,
            timezone: j.cron && !everyMs(j.cron) ? j.timezone : undefined,
        }));
        try {
            before = latest = await fetchLatest(orgId, names);
            if (!adding) {
                unwrapVoid(
                    await apiClient.POST("/api/v1/orgs/{orgId}/check-ins", {
                        params: { path: { orgId } },
                        body: { checkIns },
                    }),
                );
            }
            copiedFor = sig;
        } catch (err) {
            toastError(err, "Copied, but the check-in couldn't be saved.");
        }
    }

    const connected = (n: string): Latest | undefined => {
        const now = latest.get(n);
        return copied && now?.at && now.at !== before.get(n)?.at ? now : undefined;
    };
    const waiting = $derived(copied && names.some((n) => !connected(n)));
    $effect(() => {
        if (!waiting) return;
        const ask = untrack(() => names);
        const id = setInterval(() => {
            if (document.visibilityState !== "visible") return;
            fetchLatest(orgId, ask).then(
                (m) => (latest = m),
                () => {}, // the next one may get through
            );
        }, 3000);
        return () => clearInterval(id);
    });

    const clock = new TickingNow(30_000);
    $effect(() => clock.start());

    let root = $state<HTMLElement>();
    onMount(() => {
        const paste = root?.querySelector("textarea");
        paste?.focus();
        paste?.select();
    });
</script>

{#snippet status(job: Job)}
    {@const seen = connected(job.name)}
    {#if seen}
        <span class="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
            <StatusDot tone="success" />
            <span class="font-medium text-success-soft-text">Connected</span>
            {#if seen.machine}
                <span class="text-on-surface-muted"
                    >from <span class="font-mono">{seen.machine}</span></span
                >
            {/if}
            {#if seen.firstDue}
                <span class="text-on-surface-muted"
                    >· first due {dayTime(seen.firstDue, clock.now)}</span
                >
            {/if}
        </span>
    {:else if copied}
        <span class="flex items-center gap-2 text-sm text-on-surface-muted">
            <StatusDot tone="muted" pulse /> Waiting for a ping
        </span>
    {:else if !adding && before.has(job.name)}
        <span class="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
            <Badge variant="warning" size="sm">Already exists</Badge>
            <span class="text-on-surface">Adds a machine to it</span>
        </span>
    {/if}
{/snippet}

<RequireOrg {user}>
    <PageContainer class="space-y-5">
        <EntityDetailHeader
            title={adding ? `Add a machine to ${adding}` : "New check-in"}
            breadcrumbItems={[
                { label: "Check-ins", href: "/check-ins" },
                ...(adding ? [{ label: adding, href: checkInHref(adding) }] : []),
                { label: adding ? "Add machine" : "New check-in" },
            ]}
        />

        <div class="max-w-4xl" bind:this={root}>
            <Card padding="lg">
                <div class="space-y-5">
                    <Tabs
                        tabs={[...SETUP_KINDS]}
                        activeTab={kind}
                        onChange={(id) => {
                            kind = id as SetupKind;
                            // Kubernetes jobs are CronJobs: they run at set times.
                            form.mode = kind === "k8s" ? "cron" : "every";
                        }}
                        variant="enclosed"
                        scrollable
                    />

                    {#if kind === "cron"}
                        <Textarea
                            label="Paste from crontab -l"
                            bind:value={crontab}
                            placeholder={example("0 3 * * *")}
                            oninput={() => (renamed = {})}
                            error={tabError}
                            rows={Math.min(12, Math.max(2, lines.length + 1))}
                            spellcheck={false}
                            autocapitalize="off"
                        />
                    {/if}

                    <ul class="divide-y divide-outline empty:hidden">
                        {#each jobs as job (job.line)}
                            <li class="flex flex-wrap items-center gap-x-4 gap-y-2 py-3 first:pt-0">
                                {#if adding}
                                    <span class="font-medium text-on-surface">{adding}</span>
                                {:else}
                                    <div class="w-full sm:w-64">
                                        <Input
                                            label={kind === "cron" ? undefined : "Name"}
                                            aria-label="Name"
                                            value={job.name}
                                            maxlength={64}
                                            spellcheck={false}
                                            autocomplete="off"
                                            bind:error={
                                                () =>
                                                    kind === "cron" || nameEdited
                                                        ? nameError(job)
                                                        : undefined,
                                                () => {}
                                            }
                                            oninput={(e) => {
                                                const v = slug(e.currentTarget.value);
                                                if (kind === "cron") renamed[job.line] = v;
                                                else {
                                                    name = v;
                                                    nameEdited = true;
                                                }
                                            }}
                                        />
                                    </div>
                                    {#if kind === "cron"}
                                        <span
                                            class="text-sm text-on-surface-muted"
                                            title="{job.cron} · {job.timezone}"
                                            >{scheduleText(job.cron)}</span
                                        >
                                    {/if}
                                {/if}
                                <div class="ml-auto flex items-center gap-3">
                                    {@render status(job)}
                                    {#if connected(job.name)}
                                        <LinkButton
                                            size="sm"
                                            variant="secondary"
                                            href={checkInHref(job.name)}>Open</LinkButton
                                        >
                                    {/if}
                                </div>
                            </li>
                        {/each}
                    </ul>

                    {#if !adding}
                        {#if kind !== "cron"}
                            <ScheduleField bind:form />
                        {:else if jobs.some((j) => !lines[j.line].job?.timezone)}
                            <div class="sm:max-w-xs">
                                <TimezoneSelect label="Server's time zone" bind:value={zone} />
                            </div>
                        {/if}
                    {/if}

                    {#if jobs.length}
                        <CopyCode
                            where={code.where}
                            code={code.code}
                            primary
                            disabled={!ready}
                            onCopied={save}
                        >
                            {#if kind === "cron"}
                                {#each parts as p, i (i)}{p.before}<mark
                                        class="bg-transparent font-semibold text-on-surface"
                                        >{p.added}</mark
                                    >{p.after}{i < parts.length - 1 ? "\n" : ""}{/each}
                            {:else}{code.code}{/if}
                        </CopyCode>
                    {/if}

                    {#if copied}
                        <CopyCode where={test.where} code={test.code} />
                    {/if}
                </div>
            </Card>
        </div>
    </PageContainer>
</RequireOrg>
