import { expect, test } from "bun:test";
import { isOlderVersion, newestVersion } from "./daemon-version.js";

test("daemon versions compare by major.minor.patch", () => {
    expect(isOlderVersion("v1.9.0", "1.10.0")).toBe(true);
    expect(isOlderVersion("1.10.0", "v1.9.3")).toBe(false);
    expect(isOlderVersion("1.12.0+abc", "1.12.0")).toBe(false);
    expect(newestVersion(["1.9.0", undefined, "v1.12.1", "1.10.0"])).toBe("v1.12.1");
    expect(newestVersion([])).toBeUndefined();
});
