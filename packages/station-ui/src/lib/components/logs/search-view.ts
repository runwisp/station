// How OrgLogSearch shows hits: overlapping context merged into blocks of
// consecutive lines, and the query's terms highlighted in them.

import type { LogSearchHit, LogSearchLine } from "./types.js";

export interface BlockLine extends LogSearchLine {
    hit: boolean;
}

/**
 * A run's hits with their context as blocks of consecutive lines, in line
 * order. Hits a few lines apart share their context instead of repeating it.
 */
export function lineBlocks(hits: LogSearchHit[]): BlockLine[][] {
    const byN = new Map<number, BlockLine>();
    for (const h of hits) {
        for (const l of [...h.before, ...h.after]) {
            if (!byN.has(l.n)) byN.set(l.n, { ...l, hit: false });
        }
        byN.set(h.line.n, { ...h.line, hit: true });
    }
    const blocks: BlockLine[][] = [];
    for (const l of [...byN.values()].sort((a, b) => a.n - b.n)) {
        const block = blocks.at(-1);
        if (block && block[block.length - 1].n + 1 === l.n) block.push(l);
        else blocks.push([l]);
    }
    return blocks;
}

// A word char, as logquery has it: a Unicode letter or decimal digit.
const WORD = /[\p{L}\p{Nd}]/u;
const NOT_AFTER_WORD = "(?<![\\p{L}\\p{Nd}])";
const NOT_BEFORE_WORD = "(?![\\p{L}\\p{Nd}])";

const escapeRe = (s: string) => s.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&");

/**
 * The query's terms as one pattern that finds them in a line, for
 * highlighting. It reads the query the way the station's logquery parser does
 * (apps/backend/internal/logquery): whitespace splits terms, "…" keeps spaces,
 * \ escapes * " \, * matches anything on the line, and a term edge that is a
 * word char must sit at a word boundary. A leading or trailing * is dropped,
 * so `*Exception` marks just "Exception". null when nothing can be marked.
 */
export function termPattern(q: string, caseSensitive: boolean): RegExp | null {
    const terms: string[] = [];
    let parts: string[] = [];
    let cur = "";
    let leadStar = false;
    let trailStar = false;
    let quoted = false;
    const flush = () => {
        if (cur) parts.push(cur);
        cur = "";
    };
    const end = () => {
        flush();
        if (parts.length > 0) {
            const first = [...parts[0]][0];
            const last = [...parts[parts.length - 1]].at(-1) ?? "";
            const head = !leadStar && WORD.test(first) ? NOT_AFTER_WORD : "";
            // A term with a * may run on into a longer word (logquery Parse).
            const starred = leadStar || trailStar || parts.length > 1;
            const tail = !starred && WORD.test(last) ? NOT_BEFORE_WORD : "";
            terms.push(head + parts.map(escapeRe).join(".*?") + tail);
        }
        parts = [];
        leadStar = trailStar = false;
    };
    const chars = [...q];
    for (let i = 0; i < chars.length; i++) {
        const c = chars[i];
        if (c === "\\" && i + 1 < chars.length && `*"\\`.includes(chars[i + 1])) {
            cur += chars[++i];
            trailStar = false;
        } else if (c === '"') {
            quoted = !quoted;
        } else if (c === "*") {
            if (!cur && parts.length === 0) leadStar = true;
            flush();
            trailStar = true;
        } else if (!quoted && /\s/u.test(c)) {
            end();
        } else {
            cur += c;
            trailStar = false;
        }
    }
    end();
    return terms.length > 0 ? new RegExp(terms.join("|"), caseSensitive ? "gu" : "giu") : null;
}

/**
 * Wraps every match of re in html's text in <mark class={cls}>. html is a
 * rendered log line (ansiLineToHtml), whose colour spans can split one match
 * across several text nodes; each piece gets its own mark. The text stays
 * escaped: it only ever moves between DOM text nodes.
 */
export function markedHtml(html: string, re: RegExp | null, cls: string): string {
    if (!re) return html;
    const t = document.createElement("template");
    t.innerHTML = html;
    const nodes: Text[] = [];
    const walker = document.createTreeWalker(t.content, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) nodes.push(walker.currentNode as Text);
    const text = nodes.map((n) => n.data).join("");
    const ranges = [...text.matchAll(re)]
        .filter((m) => m[0])
        .map((m) => [m.index, m.index + m[0].length] as const);
    if (ranges.length === 0) return html;
    // Back to front, so the offsets still to come stay where they were.
    let base = text.length;
    for (let i = nodes.length - 1; i >= 0; i--) {
        const node = nodes[i];
        base -= node.data.length;
        for (let r = ranges.length - 1; r >= 0; r--) {
            const a = Math.max(ranges[r][0], base) - base;
            const b = Math.min(ranges[r][1], base + node.data.length) - base;
            if (a >= b) continue;
            const piece = node.splitText(a);
            piece.splitText(b - a);
            const mark = document.createElement("mark");
            mark.className = cls;
            piece.replaceWith(mark);
            mark.append(piece);
        }
    }
    return t.innerHTML;
}

/**
 * The query to try when q found nothing: each term with its ends opened by
 * `*`, so `cepti` becomes `*cepti*`. Terms split and escape as the station's
 * parser splits them (logquery Parse). Null when no term changes or the
 * result is past the station's 256-byte limit.
 */
export function widenQuery(q: string): string | null {
    const terms: string[] = [];
    let cur = "";
    let quoted = false;
    const chars = [...q];
    for (let i = 0; i < chars.length; i++) {
        const c = chars[i];
        if (c === "\\" && `*"\\`.includes(chars[i + 1] ?? "")) {
            cur += c + chars[++i];
        } else if (!quoted && /\s/u.test(c)) {
            if (cur) terms.push(cur);
            cur = "";
        } else {
            if (c === '"') quoted = !quoted;
            cur += c;
        }
    }
    if (cur) terms.push(cur);
    let changed = false;
    const wide = terms.map((t) => {
        const head = t.startsWith("*") ? "" : "*";
        // An unescaped trailing *: an even run of backslashes before it.
        const tail = /(^|[^\\])(\\\\)*\*$/u.test(t) ? "" : "*";
        if (head || tail) changed = true;
        return head + t + tail;
    });
    const out = wide.join(" ");
    return changed && new TextEncoder().encode(out).length <= 256 ? out : null;
}
