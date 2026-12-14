import type { RunnerCapabilities } from "@runwisp/station-ui";

type Daemon = { id: string; version?: string; capabilities?: RunnerCapabilities | null };

/**
 * Why runs on these runners won't get their secrets: the ones whose newest
 * daemon is known to lack them. Undefined when none is (an absent
 * capability is unknown, so no warning).
 */
export function secretsBlockedReason(runners: Daemon[]): string | undefined {
    const old = runners.filter((r) => r.capabilities?.secrets?.available === false);
    if (old.length === 0) return undefined;
    const [one] = old;
    if (old.length === 1 && one.version)
        return `Runs on ${one.id} will fail: its daemon is ${one.version}, secrets need 1.14.0 or newer.`;
    return `Runs on ${old.map((r) => r.id).join(", ")} will fail: secrets need daemon 1.14.0 or newer.`;
}

/** The agent version of the newest of the connections. */
export function newestAgentVersion(
    conns: { agentVersion?: string | null; connectedAt: string | Date }[],
): string | undefined {
    const time = (c: { connectedAt: string | Date }) => new Date(c.connectedAt).getTime();
    return [...conns].sort((a, b) => time(b) - time(a))[0]?.agentVersion ?? undefined;
}
