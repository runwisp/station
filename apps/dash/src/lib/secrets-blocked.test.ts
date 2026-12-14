import { expect, test } from "bun:test";
import { newestAgentVersion, secretsBlockedReason } from "./secrets-blocked.js";

const off = { available: false };
const caps = (secrets?: { available: boolean }) =>
    ({ shell: off, container: off, http: off, config: off, secrets }) as const;

test("secretsBlockedReason", () => {
    expect(secretsBlockedReason([{ id: "a", capabilities: caps() }])).toBeUndefined();
    expect(
        secretsBlockedReason([{ id: "a", capabilities: caps({ available: true }) }]),
    ).toBeUndefined();
    expect(secretsBlockedReason([{ id: "a", version: "1.13.0", capabilities: caps(off) }])).toBe(
        "Runs on a will fail: its daemon is 1.13.0, secrets need 1.14.0 or newer.",
    );
    expect(
        secretsBlockedReason([
            { id: "a", capabilities: caps(off) },
            { id: "b", version: "1.13.2", capabilities: caps(off) },
        ]),
    ).toBe("Runs on a, b will fail: secrets need daemon 1.14.0 or newer.");
});

test("newestAgentVersion", () => {
    expect(
        newestAgentVersion([
            { agentVersion: "1.13.0", connectedAt: "2026-01-01T00:00:00Z" },
            { agentVersion: "1.14.0", connectedAt: "2026-02-01T00:00:00Z" },
        ]),
    ).toBe("1.14.0");
    expect(newestAgentVersion([])).toBeUndefined();
});
