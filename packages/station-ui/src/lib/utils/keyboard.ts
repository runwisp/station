export function isSaveShortcut(event: KeyboardEvent): boolean {
    if (!event.metaKey && !event.ctrlKey) return false;
    return event.key.toLowerCase() === "s";
}

export function getSaveShortcutText(): string {
    return navigator.userAgent.toLowerCase().includes("mac") ? "⌘S" : "Ctrl+S";
}
