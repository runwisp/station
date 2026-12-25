import { expect, test } from "bun:test";
import { localInstant } from "./utils";

test("a day in a filter is the viewer's day", () => {
    expect(new Date(localInstant("2026-12-24", "00:00:00")!).toString()).toStartWith(
        "Thu Dec 24 2026 00:00:00",
    );
    expect(localInstant("2026-12-24", "00:00:00")).toEndWith("Z");
    expect(localInstant(undefined, "00:00:00")).toBeUndefined();
    expect(localInstant("nope", "00:00:00")).toBeUndefined();
});
