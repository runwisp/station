import { expect, test } from "bun:test";
import { YAML } from "bun";

// The README's quick start inlines compose.yml so it can be copied from the
// page. Comments may differ; anything compose reads may not.
test("the README's compose.yml matches the repo's", async () => {
    const root = new URL("../../../../", import.meta.url);
    const readme = await Bun.file(new URL("README.md", root)).text();
    const block = readme.match(/Save this as `compose\.yml`[^\n]*\n\n```yaml\n([\s\S]*?)```/);
    expect(block).not.toBeNull();
    const compose = await Bun.file(new URL("compose.yml", root)).text();
    expect(YAML.parse(block![1]!)).toEqual(YAML.parse(compose));
});
