import { test } from "bun:test";
import { formatAbsoluteDate, getExplanation, pinsHour, zoneSuffix } from "./schedule-format.js";

test("schedule format", () => {
    function assert(cond: boolean, msg: string) {
        if (!cond) throw new Error(msg);
    }

    assert(pinsHour("0 6 * * *"), "5 fields: the hour is the second");
    assert(!pinsHour("*/5 * * * *"), "every 5 minutes pins no hour");
    assert(pinsHour("30 0 6 * * *"), "6 fields: a leading seconds field");
    assert(!pinsHour("0 30 * * * *"), "6 fields, every hour at :30");
    assert(pinsHour("@daily"), "@daily fires at midnight");
    assert(!pinsHour("@hourly") && !pinsHour("@every 1h"), "@hourly and @every pin no hour");

    const local = Intl.DateTimeFormat().resolvedOptions().timeZone;
    assert(zoneSuffix("0 6 * * *", local) === "", "the viewer's own zone goes unsaid");
    assert(zoneSuffix("0 6 * * *", local, true) === ` (${local})`, "unless always");
    assert(zoneSuffix("0 6 * * *", "") === (local === "UTC" ? "" : " (UTC)"), "empty zone is UTC");
    assert(zoneSuffix("*/5 * * * *", "Asia/Tokyo", true) === "", "no pinned hour, no zone");

    assert(getExplanation("30 15 * * *") === "At 15:30", "24-hour times, never PM");
    assert(getExplanation("@every 1h30m") === "Every 1 hour 30 minutes", "@every is valid");
    assert(getExplanation("@every 1d") === "Invalid schedule", "in units the server takes");
    assert(
        !!formatAbsoluteDate(Date.UTC(2026, 0, 5, 15, 30), "UTC")?.includes("15:30"),
        "24-hour dates",
    );
});
