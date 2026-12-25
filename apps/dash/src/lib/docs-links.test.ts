import { expect, test } from "bun:test";
import { existsSync, readFileSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { Glob } from "bun";
import { Marked, type Token } from "marked";
import { headingId } from "./docs-search.js";

const root = resolve(import.meta.dir, "../../../..");
const marked = new Marked({ gfm: true });

function parse(file: string) {
    const links: string[] = [];
    const ids = new Set<string>();
    marked.walkTokens(marked.lexer(readFileSync(file, "utf8")), (t: Token) => {
        if (t.type === "link" || t.type === "image") links.push(t.href);
        if (t.type === "heading") ids.add(headingId(marked.parseInline(t.text, { async: false })));
    });
    return { links, ids };
}

function resolves(file: string, href: string): boolean {
    const [path, hash] = href.split("#");
    const target = path ? resolve(dirname(file), path) : file;
    if (!existsSync(target)) return false;
    return !hash || !target.endsWith(".md") || parse(target).ids.has(hash);
}

test("links between docs point at files and headings that exist", () => {
    const files = [
        ...["README.md", "SECURITY.md", "CONTRIBUTING.md"].map((f) => join(root, f)),
        ...new Glob("docs/*.md").scanSync({ cwd: root, absolute: true }),
    ];
    const broken: string[] = [];
    for (const file of files) {
        for (const href of parse(file).links) {
            if (/^([a-z]+:|\/)/i.test(href)) continue;
            if (!resolves(file, href)) broken.push(`${relative(root, file)}: ${href}`);
        }
    }
    expect(broken).toEqual([]);
});

// The dashboard builds its sidebar from that list, so a page missing there is
// unreachable.
test("docs/README.md lists every user page once, under its own title", () => {
    const index = readFileSync(join(root, "docs/README.md"), "utf8").split("## All pages")[1];
    const listed = [...index.matchAll(/^- \[([^\]]+)\]\(([a-z-]+\.md)\)/gm)].map(
        ([, title, file]) => `${file}: ${title}`,
    );
    const pages = [...new Glob("docs/[a-z]*.md").scanSync({ cwd: root })].map((file) => {
        const title = /^# (.+)$/m.exec(readFileSync(join(root, file), "utf8"))?.[1];
        return `${file.slice("docs/".length)}: ${title}`;
    });
    expect(listed.toSorted()).toEqual(pages.toSorted());
});

test("every picture in docs/images is used by a page", () => {
    const used = new Set(
        [...new Glob("docs/*.md").scanSync({ cwd: root, absolute: true })].flatMap(
            (file) => parse(file).links,
        ),
    );
    const files = [...new Glob("images/*").scanSync({ cwd: join(root, "docs") })];
    expect(files.filter((f) => !used.has(f))).toEqual([]);
});
