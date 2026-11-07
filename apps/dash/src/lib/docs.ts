// The user-facing pages of the repo's docs/ folder, compiled into the
// dashboard and served at /docs/<slug>. The markdown stays in docs/ so GitHub
// renders the same files.
import { Marked, type Tokens } from "marked";
import overview from "../../../../docs/README.md?raw";
import runners from "../../../../docs/runners.md?raw";
import tasks from "../../../../docs/tasks.md?raw";
import schedules from "../../../../docs/schedules.md?raw";
import services from "../../../../docs/services.md?raw";
import runs from "../../../../docs/runs.md?raw";
import logSearch from "../../../../docs/log-search.md?raw";
import notifications from "../../../../docs/notifications.md?raw";
import access from "../../../../docs/access.md?raw";
import api from "../../../../docs/api.md?raw";
import administration from "../../../../docs/administration.md?raw";
import signIn from "../../../../docs/sign-in.md?raw";
import reverseProxy from "../../../../docs/reverse-proxy.md?raw";
import backups from "../../../../docs/backups.md?raw";
import monitoring from "../../../../docs/monitoring.md?raw";
import configuration from "../../../../docs/configuration.md?raw";
import troubleshooting from "../../../../docs/troubleshooting.md?raw";
import license from "../../../../LICENSE?raw";

export interface DocPage {
    slug: string;
    title: string;
    file: string;
    source: string;
    /** Plain text, shown as is (the license). */
    plain?: boolean;
}

export interface DocSection {
    title: string;
    pages: DocPage[];
}

export const docSections: DocSection[] = [
    {
        title: "Using Station",
        pages: [
            { slug: "overview", title: "Overview", file: "README.md", source: overview },
            { slug: "runners", title: "Runners and daemons", file: "runners.md", source: runners },
            { slug: "tasks", title: "Tasks", file: "tasks.md", source: tasks },
            {
                slug: "schedules",
                title: "Schedules and triggers",
                file: "schedules.md",
                source: schedules,
            },
            { slug: "services", title: "Services", file: "services.md", source: services },
            { slug: "runs", title: "Runs and logs", file: "runs.md", source: runs },
            { slug: "log-search", title: "Log search", file: "log-search.md", source: logSearch },
            {
                slug: "notifications",
                title: "Notifications",
                file: "notifications.md",
                source: notifications,
            },
            { slug: "access", title: "Members and access", file: "access.md", source: access },
            { slug: "api", title: "REST API", file: "api.md", source: api },
        ],
    },
    {
        title: "Running a station",
        pages: [
            {
                slug: "administration",
                title: "Administration",
                file: "administration.md",
                source: administration,
            },
            {
                slug: "sign-in",
                title: "Email and single sign-on",
                file: "sign-in.md",
                source: signIn,
            },
            {
                slug: "reverse-proxy",
                title: "Reverse proxy",
                file: "reverse-proxy.md",
                source: reverseProxy,
            },
            { slug: "backups", title: "Backups and upgrades", file: "backups.md", source: backups },
            { slug: "monitoring", title: "Monitoring", file: "monitoring.md", source: monitoring },
            {
                slug: "configuration",
                title: "Configuration",
                file: "configuration.md",
                source: configuration,
            },
            {
                slug: "troubleshooting",
                title: "Troubleshooting",
                file: "troubleshooting.md",
                source: troubleshooting,
            },
            { slug: "license", title: "License", file: "LICENSE", source: license, plain: true },
        ],
    },
];

export const docPages: DocPage[] = docSections.flatMap((s) => s.pages);

// Diagrams in docs/images/, inlined so the page's CSS can recolour them for
// the dashboard's theme (GitHub shows the same files as plain images).
const images = import.meta.glob<string>("../../../../docs/images/*.svg", {
    query: "?raw",
    import: "default",
    eager: true,
});

const repoBlob = "https://github.com/runwisp/station/blob/main/";

/** GitHub's heading anchor, so links written for GitHub land here too. */
export function headingId(text: string): string {
    return text
        .toLowerCase()
        .replace(/<[^>]+>/g, "")
        .replace(/[^\w\- ]/g, "")
        .replace(/ /g, "-");
}

/** Points links between docs at their /docs pages; other repo files at GitHub. */
export function docHref(href: string): string {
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
            const svg = images[`../../../../docs/${href}`];
            if (!svg) return false;
            // A span: the image sits inside the paragraph marked wraps it in.
            return `<span class="diagram" role="img" aria-label="${text.replace(/"/g, "&quot;")}">${svg}</span>`;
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
