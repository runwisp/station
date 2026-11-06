// The page's breadcrumb, shown in the top bar in place of the section name.
// A detail page publishes it instead of drawing its own trail row, so the
// trail is said once.

export interface TrailItem {
    label: string;
    href?: string;
}

export const pageTrail = $state<{ items: TrailItem[] }>({ items: [] });

let owner: object | null = null;

/**
 * Shows `items()` in the top bar while the calling component lives. Call it
 * during component init. On navigation the next page may publish before the
 * old one tears down, so a page only clears the trail it still owns.
 */
export function publishTrail(items: () => TrailItem[]): void {
    const me = {};
    $effect(() => {
        owner = me;
        pageTrail.items = items();
    });
    $effect(() => () => {
        if (owner !== me) return;
        owner = null;
        pageTrail.items = [];
    });
}
