import { expect, test } from "bun:test";
import { createDocSearch } from "./docs-search.js";

const search = createDocSearch([
    {
        slug: "config",
        title: "Configuration",
        file: "configuration.md",
        source: "# Configuration\n\nIntro text.\n\n## Database URL\n\nSet `RUNWISP_DATABASE_URL` to a [Postgres](https://x.example) URL.\n\n## Ports & <b>tags</b>\n\nThe metrics port is 9787.\n",
    },
    {
        slug: "proxy",
        title: "Proxy",
        file: "proxy.md",
        source: "## Caddy\n\nPut the database behind it.\n",
    },
]);

test("searchDocs links sections, ranks heading hits first and escapes markup", () => {
    expect(search("  ")).toEqual([]);
    expect(search("nothing-here")).toEqual([]);

    const [top, ...rest] = search("database");
    expect(top.page.slug).toBe("config");
    expect(top.id).toBe("database-url");
    expect(top.heading).toBe("<mark>Database</mark> URL");
    expect(top.excerpt).toBe("Set RUNWISP_<mark>DATABASE</mark>_URL to a Postgres URL.");
    expect(rest.map((h) => h.page.slug)).toEqual(["proxy"]);

    // Every word must match; the page title counts.
    expect(search("configuration metrics").map((h) => h.id)).toEqual(["ports-amp-tags"]);
    // Source HTML is stripped, & is escaped and a term can't split an entity.
    expect(search("amp")).toEqual([]);
    expect(search("ports")[0].heading).toBe("<mark>Ports</mark> &amp; tags");
});
