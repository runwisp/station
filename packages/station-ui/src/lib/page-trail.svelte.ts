import type { Snippet } from "svelte";

// What a page shows in the top bar's card: its breadcrumb (the last crumb is
// the page's title, as on the daemon), its actions beside the search, and a
// detail page's strip under them (DESIGN.md "App shell": the task strip joins
// the header). A page publishes them instead of drawing its own heading.

export interface TrailItem {
    label: string;
    href?: string;
}

export const pageTrail = $state<{ items: TrailItem[] }>({ items: [] });
export const pageActions = $state<{ actions: Snippet | null }>({ actions: null });
export const pageStrip = $state<{ strip: Snippet | null }>({ strip: null });

// On navigation the next page may publish before the old one tears down, so
// a page only clears what it still owns.
function publisher<T>(set: (v: T) => void, empty: T) {
    let owner: object | null = null;
    return (value: () => T) => {
        const me = {};
        $effect(() => {
            owner = me;
            set(value());
        });
        $effect(() => () => {
            if (owner !== me) return;
            owner = null;
            set(empty);
        });
    };
}

// The URL each page was last at (its filters, list page and tab), so a crumb
// back to a list, or to the runner's Runs tab, returns to the view it was left
// in. The host records every navigation.
// eslint-disable-next-line svelte/prefer-svelte-reactivity -- read when a trail publishes, never rendered
const lastSeen = new Map<string, string>();

/** Records where a page is now; call it after every navigation. */
export function rememberPageUrl(url: { pathname: string; search: string }): void {
    lastSeen.set(url.pathname, url.pathname + url.search);
}

const trail = publisher<TrailItem[]>((v) => {
    pageTrail.items = v.map((i) => (i.href ? { ...i, href: lastSeen.get(i.href) ?? i.href } : i));
}, []);
const actions = publisher<Snippet | null>((v) => {
    pageActions.actions = v;
}, null);
const strip = publisher<Snippet | null>((v) => {
    pageStrip.strip = v;
}, null);

/** Shows `items()` in the top bar while the calling component lives. Call it during component init. */
export function publishTrail(items: () => TrailItem[]): void {
    trail(items);
}

/** Page actions (buttons) in the top bar, left of the theme toggle. */
export function publishActions(snippet: () => Snippet | null | undefined): void {
    actions(() => snippet() ?? null);
}

/** A detail page's strip (status, meta, actions), under the trail. */
export function publishStrip(snippet: () => Snippet | null | undefined): void {
    strip(() => snippet() ?? null);
}
