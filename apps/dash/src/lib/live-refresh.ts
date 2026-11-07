// liveRefresh keeps a page's snapshot fresh: it calls load every intervalMs
// while the tab is visible, and again when the tab or window comes back after
// more than a few seconds away. Call it inside an $effect and return the
// cleanup it gives back:
//
//     $effect(() => liveRefresh(() => load(true)));
//
// load should be a background reload: keep the old rows on screen and don't
// flash a skeleton or toast on failure.
export function liveRefresh(load: () => unknown, intervalMs = 15_000): () => void {
    let last = Date.now();
    const run = () => {
        last = Date.now();
        void load();
    };
    const id = setInterval(() => {
        if (document.visibilityState === "visible") run();
    }, intervalMs);
    const onReturn = () => {
        if (document.visibilityState === "visible" && Date.now() - last > 5_000) run();
    };
    window.addEventListener("focus", onReturn);
    document.addEventListener("visibilitychange", onReturn);
    return () => {
        clearInterval(id);
        window.removeEventListener("focus", onReturn);
        document.removeEventListener("visibilitychange", onReturn);
    };
}
