// Full-text search over the built-in docs, per heading section. Kept apart
// from docs.ts (which needs Vite's import.meta.glob) so it unit-tests in bun.
import { Lexer, parseInline } from "marked";
import type { DocPage } from "./docs.js";

/** GitHub's heading anchor, so links written for GitHub land here too. */
export function headingId(text: string): string {
    // Tags and entities (&#39;) go first, or their letters end up in the anchor.
    return text
        .toLowerCase()
        .replace(/<[^>]+>|&[^;\s]+;/g, "")
        .replace(/[^\w\- ]/g, "")
        .replace(/ /g, "-");
}

interface DocSectionText {
    page: DocPage;
    /** Heading anchor; "" for the top of the page. */
    id: string;
    heading: string;
    text: string;
}

export interface DocHit {
    page: DocPage;
    id: string;
    /** HTML: escaped text with the query's terms in <mark>. */
    heading: string;
    excerpt: string;
}

/** Markdown to searchable text: link and image targets, markup and HTML go. */
function plainText(md: string): string {
    return md
        .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
        .replace(/<[^>]+>/g, " ")
        .replace(/[`*#>|]|-{3,}/g, " ")
        .replace(/\s+/g, " ")
        .trim();
}

// One entry per h2/h3 section (and the intro above the first), so a hit links
// to its heading.
function buildSearchIndex(pages: DocPage[]): DocSectionText[] {
    return pages.flatMap((page) => {
        const out: DocSectionText[] = [{ page, id: "", heading: page.title, text: "" }];
        const tokens = page.plain ? [] : Lexer.lex(page.source, { gfm: true });
        let cur = out[0];
        if (page.plain) cur.text = plainText(page.source);
        for (const t of tokens) {
            if (t.type === "heading" && (t.depth === 2 || t.depth === 3)) {
                const html = parseInline(t.text, { async: false });
                cur = { page, id: headingId(html), heading: plainText(t.text), text: "" };
                out.push(cur);
            } else if (!(t.type === "heading" && t.depth === 1)) {
                cur.text += " " + plainText(t.raw);
            }
        }
        for (const s of out) s.text = s.text.trim();
        return out;
    });
}

function escapeHtml(s: string): string {
    return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

/**
 * Search over the given pages, indexed on first use. Hits are sections holding
 * every word of the query, best first: heading hits outrank body hits.
 */
export function createDocSearch(pages: DocPage[]) {
    let index: DocSectionText[] | undefined;
    return (query: string, limit = 20): DocHit[] =>
        search((index ??= buildSearchIndex(pages)), query, limit);
}

function search(searchIndex: DocSectionText[], query: string, limit: number): DocHit[] {
    const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
    if (!terms.length) return [];
    const mark = new RegExp(
        `(${terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|")})`,
        "gi",
    );
    // Split before escaping, so a term never lands inside an entity.
    const highlight = (s: string) =>
        s
            .split(mark)
            .map((p, i) => (i % 2 ? `<mark>${escapeHtml(p)}</mark>` : escapeHtml(p)))
            .join("");

    return searchIndex
        .map((s) => {
            const heading = s.heading.toLowerCase();
            const text = s.text.toLowerCase();
            let score = 0;
            for (const term of terms) {
                const inHeading = heading.includes(term);
                const inText = text.split(term).length - 1;
                const inTitle = s.page.title.toLowerCase().includes(term);
                if (!inHeading && !inText && !inTitle) return;
                score += (inHeading ? 10 : 0) + Math.min(inText, 5) + (inTitle ? 1 : 0);
            }
            return { s, score, text };
        })
        .filter((r) => r !== undefined)
        .sort((a, b) => b.score - a.score)
        .slice(0, limit)
        .map(({ s, text }) => {
            const at = Math.min(...terms.map((t) => text.indexOf(t)).filter((i) => i >= 0));
            let start = Number.isFinite(at) ? Math.max(0, at - 50) : 0;
            if (start > 0) start = s.text.indexOf(" ", start) + 1;
            const snippet = s.text.slice(start, start + 160);
            return {
                page: s.page,
                id: s.id,
                heading: highlight(s.heading),
                excerpt:
                    (start > 0 ? "…" : "") +
                    highlight(snippet) +
                    (start + 160 < s.text.length ? "…" : ""),
            };
        });
}
