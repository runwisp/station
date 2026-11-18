<script lang="ts">
    import { apiClient } from "#lib/api/client.js";
    import type { components } from "#lib/api/schema.js";
    import { errorMessage, unwrap } from "#lib/api/errors.js";
    import { loadInstanceOrgs, loadInstanceUsers } from "#lib/api/instance.js";
    import { untrack } from "svelte";
    import { gotoForbidden } from "#lib/auth/permissions.js";
    import PagedList from "./PagedList.svelte";
    import {
        Alert,
        Card,
        ErrorState,
        Link,
        PageContainer,
        PageHeader,
        type Column,
    } from "@runwisp/ui";
    import { formatCalendarDate, formatDateTime } from "@runwisp/ui/utils/format.js";
    import type { PageData } from "./$types";
    import LicenseCard from "./LicenseCard.svelte";

    type Instance = components["schemas"]["InstanceOutputBody"];
    type Org = components["schemas"]["InstanceOrgDTO"];
    type User = components["schemas"]["InstanceUserDTO"];

    let { data }: { data: PageData } = $props();
    let operator = $derived(!!data.user?.instance.operator);

    let instance = $state<Instance | null>(null);
    let loadError = $state<string | null>(null);
    // Adopt the load before the page renders; the license card edits it.
    $effect.pre(() => {
        const { instance: loaded, loadError: error } = data;
        untrack(() => {
            instance = loaded;
            loadError = error;
        });
    });

    function load() {
        loadError = null;
        apiClient
            .GET("/api/v1/instance")
            .then((res) => (instance = unwrap(res)))
            .catch((err) => (loadError = errorMessage(err, "The overview couldn't be loaded.")));
    }

    $effect(() => {
        if (!operator) gotoForbidden();
    });

    const SIGNUP: Record<string, string> = {
        open: "Open: anyone can sign up",
        "invite-only": "Invite only",
        disabled: "Disabled",
    };
    const yesNo = (v: boolean) => (v ? "Yes" : "No");
    const date = (iso?: string) => (iso ? formatCalendarDate(iso) : "—");

    let settings = $derived(
        instance
            ? [
                  ["Sign-up", SIGNUP[instance.signupMode] ?? instance.signupMode],
                  ["Email (SMTP)", instance.emailEnabled ? "Configured" : "Not configured"],
                  [
                      "Single sign-on",
                      !instance.oidcEnabled
                          ? "Off"
                          : instance.oidcNeedsLicense
                            ? "Paused: this provider needs a license key"
                            : instance.oidcOnly
                              ? "On, password sign-in off"
                              : "On",
                  ],
                  ["Update check", instance.updateCheckEnabled ? "On" : "Off"],
              ]
            : [],
    );

