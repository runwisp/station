import { expect, test } from "bun:test";
import { matchesTaskGlob, parseTaskGlobs, taskNameGlob, typedGlob } from "./task-glob.js";

test("matchesTaskGlob", () => {
    expect(matchesTaskGlob("", "web")).toBe(true);
    expect(matchesTaskGlob("web-*", "web-api")).toBe(true);
    expect(matchesTaskGlob("db-*, web-*", "web-api")).toBe(true);
    expect(matchesTaskGlob("db-*", "web-api")).toBe(false);
    expect(matchesTaskGlob("backup.v?", "backup.v2")).toBe(true);
    expect(matchesTaskGlob("backup.v?", "backupxv2")).toBe(false);
    expect(matchesTaskGlob("billing*", "billing/nightly")).toBe(true);
    expect(matchesTaskGlob("a?b", "a/b")).toBe(true);
});

test("a rule saved unchanged keeps its patterns", () => {
    expect(parseTaskGlobs("backup-*, nightly").join(", ")).toBe("backup-*, nightly");
    expect(parseTaskGlobs(" backup-*,nightly,,nightly ")).toEqual(["backup-*", "nightly"]);
    expect(parseTaskGlobs("")).toEqual([]);
});

test("a picked task's pattern matches it", () => {
    expect(taskNameGlob("nightly-backup")).toBe("nightly-backup");
    const odd = taskNameGlob("dump [a,b]");
    expect(parseTaskGlobs(odd)).toEqual([odd]);
    expect(matchesTaskGlob(odd, "dump [a,b]")).toBe(true);
});

test("typed text is a prefix unless it has a wildcard", () => {
    expect(typedGlob("backup-")).toBe("backup-*");
    expect(typedGlob("*-prod")).toBe("*-prod");
    expect(typedGlob(" ")).toBe("");
});
