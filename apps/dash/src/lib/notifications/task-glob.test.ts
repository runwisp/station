import { expect, test } from "bun:test";
import { matchesTaskGlob } from "./task-glob.js";

test("matchesTaskGlob", () => {
    expect(matchesTaskGlob("", "web")).toBe(true);
    expect(matchesTaskGlob("web-*", "web-api")).toBe(true);
    expect(matchesTaskGlob("db-*, web-*", "web-api")).toBe(true);
    expect(matchesTaskGlob("db-*", "web-api")).toBe(false);
    expect(matchesTaskGlob("backup.v?", "backup.v2")).toBe(true);
    expect(matchesTaskGlob("backup.v?", "backupxv2")).toBe(false);
});
