export function readDraft(key: string): unknown | null {
    try {
        const rawValue = window.localStorage.getItem(key);
        if (!rawValue) return null;
        return JSON.parse(rawValue);
    } catch {
        return null;
    }
}

export function writeDraft<T>(key: string, value: T): void {
    try {
        window.localStorage.setItem(key, JSON.stringify(value));
    } catch {
        return;
    }
}

export function removeDraft(key: string): void {
    try {
        window.localStorage.removeItem(key);
    } catch {
        return;
    }
}
