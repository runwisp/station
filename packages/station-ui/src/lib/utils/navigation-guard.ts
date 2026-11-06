interface NavigationGuardOptions {
    isBlocked: () => boolean;
    onBlockedNavigation: (href: string) => void;
}

function isPrimaryClick(event: MouseEvent): boolean {
    return (
        event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey
    );
}

function getAnchorFromEvent(event: MouseEvent): HTMLAnchorElement | null {
    const path = event.composedPath();

    for (const node of path) {
        if (node instanceof HTMLAnchorElement) return node;
    }

    return null;
}

function shouldHandleAnchor(anchor: HTMLAnchorElement): boolean {
    if (anchor.target && anchor.target !== "_self") return false;
    if (anchor.hasAttribute("download")) return false;

    const href = anchor.getAttribute("href");
    if (!href || href.startsWith("#") || href.startsWith("javascript:")) return false;

    return true;
}

function isNewRoute(nextUrl: URL, currentUrl: URL): boolean {
    return (
        nextUrl.pathname !== currentUrl.pathname ||
        nextUrl.search !== currentUrl.search ||
        nextUrl.hash !== currentUrl.hash
    );
}

export function attachNavigationGuard(options: NavigationGuardOptions): () => void {
    let currentUrl = window.location.href;

    const handleDocumentClick = (event: MouseEvent) => {
        if (!isPrimaryClick(event)) return;

        const anchor = getAnchorFromEvent(event);
        if (!anchor || !shouldHandleAnchor(anchor)) return;

        const nextUrl = new URL(anchor.href, window.location.href);
        const currentLocation = new URL(window.location.href);
        if (!isNewRoute(nextUrl, currentLocation)) return;

        if (!options.isBlocked()) {
            currentUrl = nextUrl.toString();
            return;
        }

        event.preventDefault();
        options.onBlockedNavigation(nextUrl.toString());
    };

    const handlePopState = () => {
        if (!options.isBlocked()) {
            currentUrl = window.location.href;
            return;
        }

        const attemptedUrl = window.location.href;
        if (attemptedUrl === currentUrl) return;

        window.history.pushState(null, "", currentUrl);
        options.onBlockedNavigation(attemptedUrl);
    };

    document.addEventListener("click", handleDocumentClick, true);
    window.addEventListener("popstate", handlePopState);

    return () => {
        document.removeEventListener("click", handleDocumentClick, true);
        window.removeEventListener("popstate", handlePopState);
    };
}

export function attachBeforeUnloadGuard(isBlocked: () => boolean): () => void {
    const handleBeforeUnload = (event: BeforeUnloadEvent) => {
        if (!isBlocked()) return;

        event.preventDefault();
        event.returnValue = "";
    };

    window.addEventListener("beforeunload", handleBeforeUnload);

    return () => {
        window.removeEventListener("beforeunload", handleBeforeUnload);
    };
}
