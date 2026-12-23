/**
 * Closes a live stream when its page is left and reopens it when the page
 * comes back: over plain HTTP the browser allows six connections per site, and
 * pages kept for the Back button hold on to theirs, so the seventh page would
 * never load. With whileHidden "close" a background tab gives its connection
 * up too. open must replace a stream that is still there. Returns the cleanup.
 */
export function streamWhileShown(
    open: () => void,
    close: () => void,
    whileHidden: "keep" | "close",
): () => void {
    const onShow = (e: PageTransitionEvent) => {
        if (e.persisted) open();
    };
    const onVisibility = () => (document.hidden ? close() : open());
    window.addEventListener("pagehide", close);
    window.addEventListener("pageshow", onShow);
    if (whileHidden === "close") document.addEventListener("visibilitychange", onVisibility);
    return () => {
        window.removeEventListener("pagehide", close);
        window.removeEventListener("pageshow", onShow);
        document.removeEventListener("visibilitychange", onVisibility);
    };
}
