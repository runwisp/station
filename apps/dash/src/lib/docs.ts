// The user-facing pages of the repo's docs/ folder, compiled into the
// dashboard and served at /docs/<slug>. The markdown stays in docs/ so GitHub
// renders the same files.
import { Marked, type Tokens } from "marked";
import { createDocSearch, headingId } from "./docs-search.js";
import index from "../../../../docs/README.md?raw";
import license from "../../../../LICENSE?raw";

// Lowercase names only: the uppercase ones are for contributors.
const sources = import.meta.glob<string>("../../../../docs/[a-z]*.md", {
    query: "?raw",
    import: "default",
    eager: true,
});

export interface DocPage {
    slug: string;
    title: string;
    file: string;
    source: string;
    /** Plain text, shown as is (the license). */
    plain?: boolean;
}

interface DocSection {
    title: string;
    pages: DocPage[];
}

/** The sidebar is the "All pages" list of docs/README.md: its headings and links. */
function readSections(): DocSection[] {
    const sections: DocSection[] = index
        .split(/^### /m)
        .slice(1)
        .map((part) => ({
            title: part.slice(0, part.indexOf("\n")),
            pages: [...part.matchAll(/^- \[([^\]]+)\]\(([a-z-]+)\.md\)/gm)].map(
                ([, title, slug]) => ({
                    slug,
                    title,
                    file: `${slug}.md`,
                    source: sources[`../../../../docs/${slug}.md`],
                }),
            ),
        }));
    sections[0].pages.unshift({
        slug: "overview",
        title: "Overview",
        file: "README.md",
        source: index,
    });
    sections.at(-1)?.pages.push({
        slug: "license",
        title: "License",
        file: "LICENSE",
        source: license,
        plain: true,
    });
    return sections;
}

export const docSections: DocSection[] = readSections();

export const docPages: DocPage[] = docSections.flatMap((s) => s.pages);

// Diagrams in docs/images/, inlined so the page's CSS can recolour them for
// the dashboard's theme (GitHub shows the same files as plain images).
const images = import.meta.glob<string>("../../../../docs/images/*.svg", {
    query: "?raw",
    import: "default",
    eager: true,
});

// Screenshots, by URL (scripts/docs-screenshots.ts takes them).
const screenshots = import.meta.glob<string>("../../../../docs/images/*.webp", {
    query: "?url",
    import: "default",
    eager: true,
});

const repoBlob = "https://github.com/runwisp/station/blob/main/";

/** Points links between docs at their /docs pages; other repo files at GitHub. */
function docHref(href: string): string {
    if (/^([a-z]+:|#|\/)/i.test(href)) return href;
    const [path, hash] = href.split("#");
    const file = path.replace(/^(\.\.\/|\.\/)+/, "").replace(/^docs\//, "");
    const page = docPages.find((p) => p.file === file);
    if (page) return `/docs/${page.slug}${hash ? `#${hash}` : ""}`;
    return (
        repoBlob +
        (path.startsWith("../") ? path.slice(3) : `docs/${path}`) +
        (hash ? `#${hash}` : "")
    );
}

const marked = new Marked({
    gfm: true,
    walkTokens(token) {
        if (token.type === "link") token.href = docHref(token.href);
    },
    renderer: {
        heading({ tokens, depth }) {
            const html = this.parser.parseInline(tokens);
            return `<h${depth} id="${headingId(html)}">${html}</h${depth}>\n`;
        },
        image({ href, text }) {
            const alt = text.replace(/"/g, "&quot;");
            const shot = screenshots[`../../../../docs/${href}`];
            // Taken at twice the size, for sharp text; "2x" shows them at 1:1.
            if (shot)
                return `<a class="shot" href="${shot}" target="_blank"><img srcset="${shot} 2x" src="${shot}" alt="${alt}"></a>`;
            const svg = images[`../../../../docs/${href}`];
            if (!svg) return false;
            // A span: the image sits inside the paragraph marked wraps it in.
            return `<span class="diagram" role="img" aria-label="${alt}">${svg}</span>`;
        },
        link({ href, title, tokens }) {
            const text = this.parser.parseInline(tokens);
            const external = /^https?:/.test(href);
            const attrs = external ? ' target="_blank" rel="noopener noreferrer"' : "";
            return `<a href="${href}"${title ? ` title="${title}"` : ""}${attrs}>${text}</a>`;
        },
    },
});

/** The page's h2 headings, for its "On this page" list. */
export function docToc(page: DocPage): { id: string; html: string }[] {
    if (page.plain) return [];
    return marked
        .lexer(page.source)
        .filter((t): t is Tokens.Heading => t.type === "heading" && t.depth === 2)
        .map((t) => {
            const html = marked.parseInline(t.text, { async: false });
            return { id: headingId(html), html };
        });
}

// The sources are this repo's own files, compiled in; nothing user-supplied
// is rendered, so the HTML is trusted.
export function renderDoc(page: DocPage): string {
    return marked.parse(page.source, { async: false });
}

export const searchDocs = createDocSearch(docPages);
