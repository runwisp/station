import { describe, expect, test } from "bun:test";
import {
    checkInAlerts,
    dayTime,
    lasted,
    statusLabel,
    troubleNames,
    type CheckIn,
} from "./checkins.js";
import { everyMs, fromForm, rhythm, scheduleText, toForm, validCron } from "./schedule.js";
import { addPing, nameFrom, parseCrontab, slug, testPing, validName } from "./setup.js";

const at = "2026-12-19T03:00:00Z";
const c = (name: string, over: Partial<CheckIn> = {}): CheckIn => ({
    name,
    state: "ok",
    cron: "0 3 * * *",
    timezone: "",
    lateSeconds: 0,
    disabled: false,
    machines: 1,
    machine: "web-1",
    failed: 0,
    missed: 0,
    late: 0,
    trouble: [],
    down: 0,
    downNames: [],
    lastMachine: "web-1",
    lastPingAt: at,
    ...over,
});

describe("check-ins", () => {
    test("status names counts only for several machines", () => {
        expect(statusLabel(c("a", { state: "missed", missed: 1 }))).toBe("Missed");
        expect(statusLabel(c("a", { state: "failed", machines: 14, failed: 1, missed: 2 }))).toBe(
            "1 failed, 2 missed",
        );
        expect(statusLabel(c("a", { state: "missed", machines: 5, down: 5 }))).toBe("Missed");
        const mixed = { failed: 1, late: 4, trouble: ["db-1", "db-2", "db-4"] };
        expect(troubleNames(c("a", { state: "failed", machines: 5, ...mixed }))).toBe("db-1");
    });

    test("times", () => {
        const now = new Date(2026, 11, 18, 23, 30);
        expect(dayTime(new Date(2026, 11, 19, 3, 0), now)).toBe("tomorrow 03:00");
        expect(dayTime(new Date(2026, 11, 18, 3, 0), now)).toBe("today 03:00");
        expect(lasted(7800)).toBe("2 h 10 min");
        expect(lasted(3600)).toBe("1 h");
    });

    test("overview says a down machine once and folds the rest", () => {
        const down = { machine: "db-3", missed: 3, checkIns: 5, lastPingAt: at };
        const bad = (n: string) => c(n, { state: "failed", failed: 1, trouble: ["db-1"] });
        const list = { downMachines: [down], downMachineCount: 1, checkIns: [bad("a"), c("ok")] };
        expect(checkInAlerts(list).map((a) => `${a.title} · ${a.detail}`)).toEqual([
            "db-3 stopped pinging · 3 check-ins missed",
            "a failed · on db-1",
        ]);
        const many = { ...list, checkIns: ["a", "b", "c", "d", "e", "f"].map(bad) };
        const titles = checkInAlerts(many).map((a) => a.title);
        expect(titles).toHaveLength(5);
        expect(titles[4]).toBe("3 more check-ins");
        const machines = ["db-1", "db-2", "db-3", "db-4"].map((machine) => ({ ...down, machine }));
        const quiet = c("q", { state: "missed", machines: 4, down: 4 });
        const outage = { downMachines: machines, downMachineCount: 25, checkIns: [quiet] };
        expect(checkInAlerts(outage).map((a) => `${a.title} · ${a.detail}`)).toEqual([
            "25 machines stopped pinging · db-1, db-2, db-3 +22",
        ]);
    });
});

describe("schedule", () => {
    test("words", () => {
        expect(scheduleText("@every 24h0m0s")).toBe("Every day");
        expect(scheduleText("@every 2h0m0s")).toBe("Every 2 hours");
        expect(scheduleText("@every 1h30m0s")).toBe("Every 90 minutes");
        expect(scheduleText("0 3 * * *")).toBe("At 03:00");
        expect(scheduleText("")).toBe("No schedule");
    });
    test("form round trip", () => {
        const f = toForm("@every 1h30m0s", "");
        expect(everyMs(fromForm(f).cron)).toBe(90 * 60_000);
        expect(fromForm(toForm("0 3 * * *", "Europe/Bratislava"))).toEqual({
            cron: "0 3 * * *",
            timezone: "Europe/Bratislava",
        });
    });
    test("cron validity", () => {
        const bad = ["61 * * * *", "* * *", "x * * * *", "0 25 * * *", ""];
        expect(bad.filter(validCron)).toEqual([]);
        const good = ["0 3 * * *", "*/5 * * * *", "0 6 1 1,4 *", "30 3 * * mon-fri"];
        expect(good.filter((s) => !validCron(s))).toEqual([]);
    });
    test("rhythm offers what pings keep to, first tests aside", () => {
        const pings = (...ds: Date[]) => ds.map((d) => ({ at: d.toISOString(), exitCode: 0 }));
        const dec = (d: number, h: number, m: number) => new Date(2026, 11, d, h, m, 7);
        const hourly = [9, 10, 11, 12, 13, 14, 15].map((h) => dec(18, h, 10));
        expect(rhythm(pings(dec(18, 8, 43), ...hourly))).toBe("10 * * * *");
        // Pings come when a job ends: a few minutes later on some days.
        const nightly = [1, 2, 3, 4, 5, 6].map((d) => dec(d, 3, d % 3));
        expect(rhythm(pings(dec(1, 16, 20), ...nightly))).toBe("0 3 * * *");
        const work = [7, 8, 9, 10, 11, 14, 15, 16].map((d) => dec(d, 1, 0));
        expect(rhythm(pings(...work))).toBe("0 1 * * 1-5");
        expect(rhythm(pings(...[0, 5, 10, 15, 20].map((m) => dec(18, 9, m))))).toBe("*/5 * * * *");
        expect(rhythm(pings(dec(1, 1, 0), dec(2, 9, 0), dec(5, 4, 0), dec(5, 5, 0)))).toBe("");
        expect(rhythm(pings(dec(18, 9, 0), dec(18, 9, 1)))).toBe("");
    });
});

describe("setup", () => {
    test("names from commands", () => {
        const cmds: [string, string][] = [
            ["/usr/bin/python3 /opt/x/feed_import.py --all", "feed_import"],
            ["cd /srv && php artisan queue:prune", "artisan-queue-prune"],
            ["root /usr/sbin/logrotate /etc/l.conf", "logrotate"],
            ["certbot renew -q", "certbot-renew"],
            ["flock -n /run/x.lock /usr/local/bin/Sync-All.sh", "sync-all"],
        ];
        for (const [cmd, name] of cmds) expect(nameFrom(cmd)).toBe(name);
        expect(cmds.every(([cmd]) => validName(nameFrom(cmd)))).toBe(true);
        expect([validName("new"), validName("a b"), validName("")]).toEqual([false, false, false]);
        expect(slug("--My Job!")).toBe("my-job-");
    });

    test("crontab", () => {
        const lines = parseCrontab(
            [
                "MAILTO=ops@example.com",
                "# x",
                "0 3 * * * a.sh",
                "CRON_TZ=Europe/Prague",
                "0 4 * * * a.sh",
                "@daily certbot renew",
                "@reboot b.sh",
                "0 5 * * * c.sh; curl https://s/ping/rwping_1/c",
                "nope",
            ].join("\n"),
        );
        expect(lines.map((l) => l.job?.name ?? !!l.bad)).toEqual([
            false,
            false,
            "a",
            false,
            "a-2",
            "certbot-renew",
            false,
            false,
            true,
        ]);
        expect(lines[2].job?.timezone).toBe("");
        expect(lines[4].job?.timezone).toBe("Europe/Prague");
        expect(lines[5].job?.cron).toBe("0 0 * * *");
    });

    test("the ping lands after the command, before a comment or input", () => {
        const add = (raw: string) => {
            const r = addPing(raw, "PING");
            return r.before + r.added + r.after;
        };
        expect(add("0 3 * * * a.sh ")).toBe("0 3 * * * a.sh; PING");
        expect(add("0 3 * * * a.sh & # nightly")).toBe("0 3 * * * a.sh; PING # nightly");
        expect(add("0 3 * * * a.sh >/dev/null 2>&1;")).toBe("0 3 * * * a.sh >/dev/null 2>&1; PING");
        expect(add("0 3 * * * echo 'a # b' \\# c")).toBe("0 3 * * * echo 'a # b' \\# c; PING");
        expect(add('0 3 * * * a.sh "$(date +\\%F)"')).toBe('0 3 * * * a.sh "$(date +\\%F)"; PING');
        expect(add("0 3 * * * find /x -exec rm {} \\;")).toBe(
            "0 3 * * * find /x -exec rm {} \\;; PING",
        );
        expect(add("0 3 * * * find /x -exec rm {} \\; ; # old")).toBe(
            "0 3 * * * find /x -exec rm {} \\;; PING # old",
        );
        expect(add("0 3 * * * echo \\\\;")).toBe("0 3 * * * echo \\\\; PING");
        expect(add("0 3 * * * mail x%hello")).toBe("0 3 * * * mail x; PING %hello");
    });

    test("one test line covers every job", () => {
        const url = (n: string) => `https://s/ping/k/${n}`;
        expect(testPing("cron", url, ["a", "b"]).code).toContain('"https://s/ping/k/{a,b}"');
        expect(testPing("url", url, ["a"]).code).toBe("https://s/ping/k/a");
    });
});

// The setup page blocks on a name used twice, so the import must not make one.
test("imported crontab lines never share a name", () => {
    const names = parseCrontab(
        "0 1 * * * /opt/backup.sh\n0 2 * * * /srv/backup.sh\n0 3 * * * /opt/backup-2.sh",
    ).map((l) => l.job?.name);
    expect(names).not.toContain(undefined);
    expect(new Set(names).size).toBe(3);
});
