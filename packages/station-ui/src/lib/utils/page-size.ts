// Rows per page is one choice for every list, remembered in the browser.

const KEY = "runwisp:page-size";

export const PAGE_SIZES = [20, 50, 100];

export function savedPageSize(): number {
    try {
        const n = Number(localStorage.getItem(KEY));
        return PAGE_SIZES.includes(n) ? n : PAGE_SIZES[0];
    } catch {
        // No localStorage (private mode, SSR): the default.
        return PAGE_SIZES[0];
    }
}

export function savePageSize(n: number): void {
    try {
        localStorage.setItem(KEY, String(n));
    } catch {
        // Not remembered; the choice still holds for this page.
    }
}
