import { describe, expect, test } from "bun:test";
import { groupPatch } from "./task-group.js";

type Body = Parameters<typeof groupPatch>[0];
const body = (over: Record<string, unknown> = {}): Body =>
    ({
        name: "backup",
        timeout: 60000,
        env: { A: "1" },
        enabled: true,
        clear: [],
        ...over,
    }) as unknown as Body;

describe("groupPatch", () => {
    test("sends only changed keys", () => {
        expect(groupPatch(body(), body({ timeout: 90000 }), [])).toEqual({ timeout: 90000 });
    });
    test("nothing changed sends nothing", () => {
        expect(groupPatch(body(), body(), [])).toEqual({});
    });
    test("compares objects by value", () => {
        expect(groupPatch(body(), body({ env: { A: "2" } }), [])).toEqual({ env: { A: "2" } });
    });
    test("forced keys go out unchanged", () => {
        expect(groupPatch(body(), body(), ["env"])).toEqual({ env: { A: "1" } });
    });
    test("a forced empty env goes out as {}", () => {
        expect(groupPatch(body(), body({ env: undefined }), ["env"])).toEqual({ env: {} });
    });
    test("clear lists only newly emptied or forced fields", () => {
        const base = body({ clear: ["maxRetries"] });
        expect(groupPatch(base, body({ clear: ["maxRetries", "timeout"] }), [])).toEqual({
            clear: ["timeout"],
        });
        expect(groupPatch(base, body({ clear: ["maxRetries"] }), ["maxRetries"])).toEqual({
            clear: ["maxRetries"],
        });
    });
});
