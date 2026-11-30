/**
 * Reads the station's outgoing email from a Mailpit instance
 * (https://mailpit.axllent.org) the station sends SMTP to. Specs that need an
 * email link skip themselves unless RUNWISP_E2E_MAILPIT_URL points at Mailpit's
 * HTTP API, e.g. http://127.0.0.1:8025 with the station run as
 * RUNWISP_SMTP_HOST=127.0.0.1 RUNWISP_SMTP_PORT=1025.
 */
export const MAILPIT_URL = process.env.RUNWISP_E2E_MAILPIT_URL;

interface MessageSummary {
    ID: string;
}

/**
 * Wait for an email to `to` whose body holds a link containing `path` and
 * return that link. Polls because SMTP delivery races the HTTP response.
 */
export async function waitForEmailLink(
    to: string,
    path: string,
    timeoutMs = 15_000,
): Promise<string> {
    if (!MAILPIT_URL) throw new Error("RUNWISP_E2E_MAILPIT_URL is not set");
    const pattern = new RegExp(`https?://\\S*${path.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}\\S*`);
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
        const search = await fetch(
            `${MAILPIT_URL}/api/v1/search?query=${encodeURIComponent(`to:"${to}"`)}`,
        );
        const { messages } = (await search.json()) as { messages: MessageSummary[] };
        for (const m of messages ?? []) {
            const msg = (await (await fetch(`${MAILPIT_URL}/api/v1/message/${m.ID}`)).json()) as {
                Text: string;
            };
            const link = msg.Text.match(pattern)?.[0];
            if (link) return link;
        }
        await new Promise((r) => setTimeout(r, 300));
    }
    throw new Error(`no email to ${to} with a ${path} link within ${timeoutMs}ms`);
}
