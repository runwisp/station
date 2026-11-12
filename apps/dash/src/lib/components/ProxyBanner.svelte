<!--
  Tells the instance operator their requests reach the station through a proxy
  it doesn't trust (/me's instance.untrustedProxy, sent to the operator only).
  Dismissed per proxy address, so it stays quiet until the address changes.
-->
<script lang="ts">
    import { Alert, Link } from "@runwisp/ui";

    let { proxy }: { proxy: string } = $props();

    const key = "proxyBannerDismissed";
    let dismissed = $state(localStorage.getItem(key));
</script>

{#if dismissed !== proxy}
    <Alert
        variant="warning"
        title="Your reverse proxy isn't trusted"
        dismissible
        onDismiss={() => {
            localStorage.setItem(key, proxy);
            dismissed = proxy;
        }}
        class="m-4 mb-0 md:m-6 md:mb-0"
    >
        Requests reach this Station through <code>{proxy}</code>, which isn't in
        <code>RUNWISP_HTTP_TRUSTED_PROXIES</code>, so its forwarding headers are ignored: every
        client shares the proxy's address for sign-in rate limits, and HTTPS requests look like
        plain HTTP to the Station, so the session cookie isn't marked <code>Secure</code>. Set
        <code>RUNWISP_HTTP_TRUSTED_PROXIES={proxy}</code> and restart the Station.
        <Link href="/docs/reverse-proxy">Reverse proxy setup</Link>
    </Alert>
{/if}
