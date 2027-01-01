import { describe, expect, test } from "bun:test";
import {
    canonPatch,
    envProblem,
    envRowErrors,
    fromEnvRows,
    looksSecret,
    parseDotenv,
    pasteDotenv,
    patchSince,
    toEnvRows,
    variableNames,
    type EnvRow,
} from "./env-rows.js";
import type { SecretRef } from "./types.js";

const saved: SecretRef[] = [
    { name: "DB_PASSWORD", source: "station" },
    { name: "API_TOKEN", source: "station" },
    { name: "TOML_KEY", source: "toml" },
];
const names = ["DB_PASSWORD", "API_TOKEN"];

describe("env rows", () => {
    test("untouched rows send the env and no secret changes", () => {
        const rows = toEnvRows({ HOST: "x" }, saved);
        expect(rows.map((r) => [r.key, r.secret, r.sealedFrom, r.source])).toEqual([
            ["HOST", false, undefined, undefined],
            ["DB_PASSWORD", true, "DB_PASSWORD", undefined],
            ["API_TOKEN", true, "API_TOKEN", undefined],
            ["TOML_KEY", true, undefined, "toml"],
        ]);
        expect(fromEnvRows(rows, names)).toEqual({ env: { HOST: "x" }, secrets: {} });
    });

    test("rename moves the sealed value", () => {
        const rows = toEnvRows({}, saved);
        rows[0]!.key = "PG_PASSWORD";
        expect(fromEnvRows(rows, names).secrets).toEqual({
            PG_PASSWORD: { copyFrom: "DB_PASSWORD" },
            DB_PASSWORD: null,
        });
    });

    test("unlocking a saved secret makes it plain and removes the secret", () => {
        const rows = toEnvRows({}, saved);
        Object.assign(rows[0]!, { secret: false, value: "hunter2" });
        expect(fromEnvRows(rows, names)).toEqual({
            env: { DB_PASSWORD: "hunter2" },
            secrets: { DB_PASSWORD: null },
        });
    });

    test("locking a plain row sends its value as a secret", () => {
        const rows = toEnvRows({ SMTP: "pw" }, []);
        rows[0]!.secret = true;
        expect(fromEnvRows(rows, [])).toEqual({ env: {}, secrets: { SMTP: { value: "pw" } } });
    });

    test("replacing, trashing and blank names", () => {
        const rows = toEnvRows({}, saved).filter((r) => r.key !== "API_TOKEN");
        Object.assign(rows[0]!, { replace: true, value: "new" });
        rows.push({ key: "  ", value: "dropped", secret: false });
        expect(fromEnvRows(rows, names).secrets).toEqual({
            DB_PASSWORD: { value: "new" },
            API_TOKEN: null,
        });
    });

    test("a later row with the same name wins", () => {
        const rows: EnvRow[] = [
            { key: "A", value: "1", secret: false },
            { key: "A", value: "2", secret: true },
            { key: "B", value: "1", secret: true },
            { key: "B", value: "2", secret: false },
        ];
        expect(fromEnvRows(rows)).toEqual({ env: { B: "2" }, secrets: { A: { value: "2" } } });
    });

    test("a patch round-trips through the rows", () => {
        const patch = {
            PG_PASSWORD: { copyFrom: "DB_PASSWORD" },
            DB_PASSWORD: null,
            API_TOKEN: { value: "t" },
            NEW: { value: "n" },
        };
        const rows = toEnvRows({ X: "1" }, saved, patch);
        const out = fromEnvRows(rows, names);
        expect(out.env).toEqual({ X: "1" });
        expect(canonPatch(out.secrets)).toBe(canonPatch(patch));
    });

    test("canonPatch ignores key order and treats empty as none", () => {
        expect(canonPatch({ a: null, b: { value: "1" } })).toBe(
            canonPatch({ b: { value: "1" }, a: null }),
        );
        expect(canonPatch({})).toBe(canonPatch(undefined));
    });
});

describe("looksSecret", () => {
    test.each([
        "DB_PASSWORD",
        "github_token",
        "API_KEY",
        "APIKEY",
        "AUTH",
        "SENTRY_DSN",
        "PASS",
        "AWS_SECRET_ACCESS_KEY",
    ])("%s", (name) => expect(looksSecret(name, "")).toBe(true));
    test.each(["PWD", "KEYBOARD", "MONKEY", "PASSAGE", "HOST", "KEYS_DIR"])("not %s", (name) =>
        expect(looksSecret(name, "x")).toBe(false),
    );
    test("values", () => {
        expect(looksSecret("DATABASE_URL", "postgres://app:s3cret@db/app")).toBe(true);
        expect(looksSecret("BROKER", "amqp://:pw@queue:5672")).toBe(true);
        expect(looksSecret("CERT", "-----BEGIN RSA PRIVATE KEY-----\n...")).toBe(true);
        expect(looksSecret("SITE", "https://example.com/a:b@c")).toBe(false);
        expect(looksSecret("SITE", "https://example.com")).toBe(false);
    });
});

describe("parseDotenv", () => {
    test("quoting, comments and export", () => {
        const text = [
            "# a comment",
            "",
            "export A=1",
            'B="two words\\nline two"',
            "C='single $NOT # kept'",
            "D=plain # inline comment",
            "E=x#not-a-comment",
            "not a line",
            "F=",
        ].join("\n");
        expect(parseDotenv(text)).toEqual([
            { key: "A", value: "1" },
            { key: "B", value: "two words\nline two" },
            { key: "C", value: "single $NOT # kept" },
            { key: "D", value: "plain" },
            { key: "E", value: "x#not-a-comment" },
            { key: "F", value: "" },
        ]);
    });

    test("a quoted value over several lines", () => {
        expect(parseDotenv('K="-----BEGIN X-----\nabc\n-----END X-----"\nN=1')).toEqual([
            { key: "K", value: "-----BEGIN X-----\nabc\n-----END X-----" },
            { key: "N", value: "1" },
        ]);
    });

    test("no KEY=value line is no .env", () => {
        expect(parseDotenv("JUST_A_NAME")).toBeNull();
        expect(parseDotenv("# only\n\n")).toBeNull();
    });
});

describe("pasteDotenv", () => {
    test("expands into rows, updating existing names and auto-locking", () => {
        const rows: EnvRow[] = [
            { key: "HOST", value: "old", secret: false },
            ...toEnvRows({}, [{ name: "DB_PASSWORD", source: "station" }]),
            { key: "", value: "", secret: false },
        ];
        const out = pasteDotenv(rows, 2, "HOST=new\nDB_PASSWORD=pw\nAPI_TOKEN=t\nPORT=80")!;
        expect(out.map((r) => [r.key, r.value, r.secret, !!r.replace])).toEqual([
            ["HOST", "new", false, false],
            ["DB_PASSWORD", "pw", true, true],
            ["API_TOKEN", "t", true, false],
            ["PORT", "80", false, false],
        ]);
        expect(pasteDotenv(rows, 0, "JUST_TEXT")).toBeNull();
    });
});

test("variableNames", () => {
    expect(variableNames({ HOST: "x" }, saved, { DB_PASSWORD: null, NEW: { value: "1" } })).toEqual(
        [
            { name: "API_TOKEN", secret: true },
            { name: "HOST", secret: false },
            { name: "NEW", secret: true },
            { name: "TOML_KEY", secret: true },
        ],
    );
});

test("rows a map can't hold are errors", () => {
    const row = (key: string, value = ""): EnvRow => ({ key, value, secret: false });
    expect(
        envRowErrors([row("REGION", "eu"), row(" REGION", "us"), row("", "x"), row("")]),
    ).toEqual([undefined, "Already used", "Needs a name", undefined]);
    // A saved secret whose name was emptied would be deleted; a row over a
    // runwisp.toml secret is an override.
    const rows = toEnvRows({ TOML_KEY: "x" }, saved);
    expect(envProblem(rows)).toBeNull();
    rows[1]!.key = "";
    expect(envProblem(rows)).toBe("Environment variable: Needs a name");
});

test("patchSince keeps what changed after the save went out", () => {
    const sent = { A: { value: "1" }, B: null };
    expect(patchSince(sent, sent)).toEqual({});
    expect(patchSince(sent, { ...sent, A: { value: "2" } })).toEqual({ A: { value: "2" } });
});

// A template's blank value with a note after it: the note must not become the value.
test("a pasted blank value drops its comment", () => {
    expect(parseDotenv("API_TOKEN= # ask the admin\nHOST=db # primary")).toEqual([
        { key: "API_TOKEN", value: "" },
        { key: "HOST", value: "db" },
    ]);
});
