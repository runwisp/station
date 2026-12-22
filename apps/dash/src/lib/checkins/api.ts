import { apiClient } from "#lib/api/client.js";
import { unwrap, unwrapVoid } from "#lib/api/errors.js";
import type { operations } from "#lib/api/schema.js";
import type { CheckInList, PingKey } from "./checkins.js";

export type CheckInQuery = NonNullable<operations["check-ins-list"]["parameters"]["query"]>;

export async function fetchCheckIns(orgId: string, query: CheckInQuery): Promise<CheckInList> {
    return unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/check-ins", {
            params: { path: { orgId }, query },
        }),
    );
}

export async function patchCheckIn(
    orgId: string,
    name: string,
    body: { cron?: string; timezone?: string; lateSeconds?: number; disabled?: boolean },
): Promise<void> {
    unwrap(
        await apiClient.PATCH("/api/v1/orgs/{orgId}/check-ins/{name}", {
            params: { path: { orgId, name } },
            body,
        }),
    );
}

export async function deleteCheckIn(orgId: string, name: string): Promise<void> {
    unwrapVoid(
        await apiClient.DELETE("/api/v1/orgs/{orgId}/check-ins/{name}", {
            params: { path: { orgId, name } },
        }),
    );
}

// Created on first use; needs checkins.manage.edit.
export async function fetchPingKey(orgId: string): Promise<PingKey> {
    return unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/ping-key", { params: { path: { orgId } } }),
    );
}

/** A check-in's latest ping. firstDue: only tests came yet, so when it starts to count. */
export type Latest = { at: string; machine: string; firstDue?: string };

/** The latest ping of each of these check-ins that exists; at is "" before the first. */
export async function fetchLatest(orgId: string, names: string[]): Promise<Map<string, Latest>> {
    const { checkIns } = await fetchCheckIns(orgId, { name: names, limit: 200 });
    // The list shows a failing machine's ping over a later one, which would
    // hide the ping awaited here; one check-in's own page has every machine.
    if (names.length === 1 && checkIns.length === 1) {
        const c = unwrap(
            await apiClient.GET("/api/v1/orgs/{orgId}/check-ins/{name}", {
                params: { path: { orgId, name: names[0] } },
            }),
        );
        const last = c.machineList.reduce<(typeof c.machineList)[number] | undefined>(
            (a, m) => (!a || Date.parse(m.lastPingAt) > Date.parse(a.lastPingAt) ? m : a),
            undefined,
        );
        const firstDue = last?.state === "connected" ? last.expectedAt : undefined;
        return new Map([
            [c.name, { at: last?.lastPingAt ?? "", machine: last?.machine ?? "", firstDue }],
        ]);
    }
    return new Map(
        checkIns.map((c) => [
            c.name,
            {
                at: c.lastPingAt ?? "",
                machine: c.lastMachine,
                firstDue: c.state === "connected" ? c.nextAt : undefined,
            },
        ]),
    );
}
