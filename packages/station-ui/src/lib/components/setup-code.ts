/**
 * The setup code in what the operator pasted on the setup page: the whole
 * link from the station's log (whatever its host), the log line itself, or
 * the bare code.
 */
export function setupCode(pasted: string): string {
    const s = pasted.trim();
    const m = s.match(/[?&]setup=([^&\s#"]+)/);
    return m ? decodeURIComponent(m[1]!) : s;
}
