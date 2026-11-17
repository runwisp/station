import { apiClient } from "#lib/api/client.js";

/**
 * Read an archived-log response as text. Archives are stored gzipped, and the
 * blob endpoint serves them as `application/gzip` without `Content-Encoding`,
 * so the browser hands over the compressed bytes. The gzip magic (0x1f 0x8b)
 * decides: inflate when it's there, else decode the body as UTF-8.
 */
export async function readArchiveText(res: Response): Promise<string> {
    const buf = await res.arrayBuffer();
    const bytes = new Uint8Array(buf);
    const isGzip = bytes.length >= 2 && bytes[0] === 0x1f && bytes[1] === 0x8b;
    if (isGzip && typeof DecompressionStream !== "undefined") {
        const ds = new DecompressionStream("gzip");
        const stream = new Blob([buf]).stream().pipeThrough(ds);
        return await new Response(stream).text();
    }
    return new TextDecoder().decode(buf);
}

/**
 * Save a run's log. A single stored object (the usual archive) is
 * handed to the browser as a plain link to its signed URL, the same one the
 * logs/download endpoint redirects to, so it streams to disk as
 * <runId>.log.gz instead of passing through page memory. Only a
 * streamed run's several chunks are fetched and joined here into
 * <runId>.log (readArchiveText inflates each).
 */
export async function downloadArchive(
    orgId: string,
    runnerId: string,
    runId: string,
): Promise<void> {
    const parts = await apiClient.GET(
        "/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/logs/parts",
        { params: { path: { orgId, runnerId, runId } } },
    );
    if (parts.response.status === 404) throw new Error("This run has no archived log.");
    if (parts.error || !parts.data) {
        throw new Error(`Log download failed (HTTP ${parts.response.status}).`);
    }
    const urls = parts.data.parts ?? [];
    if (urls.length === 1) {
        save(urls[0], `${runId}.log.gz`);
        return;
    }
    let text = "";
    for (const url of urls) {
        const res = await fetch(url);
        if (!res.ok) throw new Error(`Log download failed (HTTP ${res.status}).`);
        text += await readArchiveText(res);
    }
    const href = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
    save(href, `${runId}.log`);
    URL.revokeObjectURL(href);
}

function save(href: string, filename: string): void {
    const a = document.createElement("a");
    a.href = href;
    // download is ignored cross-origin; a new tab keeps a text/plain storage
    // response from replacing the dashboard.
    a.download = filename;
    a.target = "_blank";
    a.rel = "noopener";
    a.click();
}
