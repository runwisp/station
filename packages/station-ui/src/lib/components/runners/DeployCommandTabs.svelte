<!--
  The "how do I connect a runner" commands: the daemon in Docker, as a
  `docker run` line or a compose service, or the binary as a systemd service.
  Shared by RunnerDeployInstructions (real token) and ConnectDaemonModal
  (placeholder until a token is generated).
-->

<script lang="ts">
    import { Container, Layers, Terminal } from "@lucide/svelte";
    import { CodeBlock, Input, Tabs } from "@runwisp/ui";

    interface Props {
        /** Token to embed; callers pass a placeholder before one exists. */
        token: string;
        /**
         * The station's public origin, when it knows one (RUNWISP_DASH_URL or the
         * operator's sign-in address). Falls back to the current origin; editable.
         */
        stationUrl?: string;
    }

    let { token, stationUrl: knownUrl }: Props = $props();

    type DeployTab = "docker" | "compose" | "binary";

    let activeTab = $state<DeployTab>("docker");

    // The daemon derives the WebSocket endpoint itself (wss + /api/v1/runner/ws),
    // so it must be given the bare https origin: no ws scheme, no path.
    function toOrigin(raw: string): string {
        try {
            const u = new URL(raw.trim());
            const protocol =
                u.protocol === "wss:" ? "https:" : u.protocol === "ws:" ? "http:" : u.protocol;
            return `${protocol}//${u.host}`;
        } catch {
            return raw.trim();
        }
    }

    function defaultUrl(): string {
        return toOrigin(knownUrl || window.location.origin);
    }

    // svelte-ignore state_referenced_locally -- seeded once; the user may edit it
    let urlInput = $state(defaultUrl());
    const stationUrl = $derived(toOrigin(urlInput));

    // An http:// station URL (self-host / local dev) is rejected by the daemon
    // unless RUNWISP_STATION_ALLOW_INSECURE=true is set, so emit it in that case.
    const insecure = $derived(/^http:\/\//i.test(stationUrl));

    // Inside a container, localhost is the container itself, not the station's
    // host, so the Docker commands reach a loopback station through
    // host.docker.internal (mapped to the host by --add-host / extra_hosts).
    const dockerUrl = $derived.by(() => {
        try {
            const u = new URL(stationUrl);
            const h = u.hostname;
            if (h !== "localhost" && h !== "[::1]" && !h.startsWith("127.")) return null;
            u.hostname = "host.docker.internal";
            return `${u.protocol}//${u.host}`;
        } catch {
            return null;
        }
    });

    const image = "runwisp/runwisp:latest-docker";

    const dockerSnippet = $derived(
        [
            "docker run -d \\",
            "  --name runwisp \\",
            "  --restart=unless-stopped \\",
            // A cached latest-docker can be a daemon too old for this station.
            "  --pull=always \\",
            ...(dockerUrl ? ["  --add-host=host.docker.internal:host-gateway \\"] : []),
            `  -e RUNWISP_STATION_URL=${dockerUrl ?? stationUrl} \\`,
            `  -e RUNWISP_STATION_TOKEN=${token} \\`,
            "  -e RUNWISP_ALLOW=station-defaults \\",
            ...(insecure ? ["  -e RUNWISP_STATION_ALLOW_INSECURE=true \\"] : []),
            "  -v /var/run/docker.sock:/var/run/docker.sock \\",
            "  -v runwisp-data:/var/lib/runwisp \\",
            `  ${image} station`,
        ].join("\n"),
    );

    const composeSnippet = $derived(`services:
  runwisp:
    image: ${image}
    command: station
    restart: unless-stopped
    environment:
      RUNWISP_STATION_URL: ${dockerUrl ?? stationUrl}
      RUNWISP_STATION_TOKEN: ${token}
      RUNWISP_ALLOW: station-defaults${
          insecure ? '\n      RUNWISP_STATION_ALLOW_INSECURE: "true"' : ""
      }${dockerUrl ? '\n    extra_hosts: ["host.docker.internal:host-gateway"]' : ""}
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - runwisp-data:/var/lib/runwisp

volumes:
  runwisp-data:`);

    // The variables go after sudo, which drops them otherwise; service install
    // copies every RUNWISP_* one into the unit's 0600 env file. `| sudo sh`
    // installs to /usr/local/bin; call it by full path, since sudo's secure_path
    // leaves that out on RHEL-family hosts.
    const binarySnippet = $derived(
        [
            "curl -fsSL https://get.runwisp.com | sudo sh",
            "sudo \\",
            `  RUNWISP_STATION_URL=${stationUrl} \\`,
            `  RUNWISP_STATION_TOKEN=${token} \\`,
            "  RUNWISP_ALLOW=station-defaults \\",
            ...(insecure ? ["  RUNWISP_STATION_ALLOW_INSECURE=true \\"] : []),
            "  /usr/local/bin/runwisp service install --station",
        ].join("\n"),
    );

    const snippets = $derived({
        docker: dockerSnippet,
        compose: composeSnippet,
        binary: binarySnippet,
    });

    const tabs: { id: DeployTab; label: string; icon: typeof Container }[] = [
        { id: "docker", label: "Docker", icon: Container },
        { id: "compose", label: "Docker Compose", icon: Layers },
        { id: "binary", label: "Binary", icon: Terminal },
    ];
</script>

<div class="space-y-3">
    <div>
        <label
            for="deploy-station-url"
            class="text-on-surface-faint mb-1.5 block font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
        >
            Station URL the runner connects to
        </label>
        <Input id="deploy-station-url" bind:value={urlInput} size="sm" spellcheck={false} />
    </div>

    <div>
        <!-- Tab bar: scrolls sideways when the labels outgrow the container. -->
        <div class="overflow-x-auto">
            <Tabs
                {tabs}
                {activeTab}
                onChange={(id) => (activeTab = id as DeployTab)}
                variant="enclosed"
                class="w-max min-w-full whitespace-nowrap"
            />
        </div>
        <div class="mt-3">
            <CodeBlock
                code={snippets[activeTab]}
                size="sm"
                class="text-left [&_pre]:break-all [&_pre]:whitespace-pre-wrap"
            />
        </div>
    </div>

    <p class="text-on-surface-muted text-xs">
        {#if activeTab === "binary"}
            Installs a systemd service (Linux) that runs as root and starts on boot.
            {#if dockerUrl}
                A localhost URL works on this machine only; for another machine, put this server's
                address in the URL above.
            {/if}
        {:else}
            {#if dockerUrl}
                This station is on localhost, so the command reaches it through
                <code class="font-mono">host.docker.internal</code>, which works on this machine
                only. For another machine, put this server's address in the URL above.
            {/if}
            The Docker socket gives whoever can create tasks root on this machine; drop it and use
            <code class="font-mono">runwisp/runwisp:latest</code> for Shell and HTTP tasks only.
            Keep the <code class="font-mono">runwisp-data</code> volume: it holds the runner's identity.
        {/if}
        {#if insecure}
            Plain <code class="font-mono">http://</code> sends the token unencrypted: fine on a network
            you trust, use HTTPS anywhere else.
        {/if}
    </p>
</div>
