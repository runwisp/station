import { spawn, type ChildProcess } from "node:child_process";
import {
    existsSync,
    mkdtempSync,
    readFileSync,
    writeFileSync,
    createWriteStream,
    type WriteStream,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { randomUUID } from "node:crypto";

// Daemon checkout: RUNWISP_DIR, else the worktree `moon run connect-daemon`
// checks out and builds (it builds there whatever RUNWISP_DIR says).
const DAEMON_DIR =
    process.env.RUNWISP_DIR ??
    fileURLToPath(new URL("../../../../tmp/connect-daemon/runwisp", import.meta.url));
/** The daemon binary the real-runner spec drives; it skips when absent. */
export const RUNNER_BINARY = process.env.RUNWISP_BINARY ?? join(DAEMON_DIR, "apps/runwisp/runwisp");
const DEFAULT_DEMO_TOML = join(DAEMON_DIR, "apps/runwisp/internal/demo/runwisp.toml");

export interface RunnerOptions {
    /** Station URL the daemon dials for both REST + WS. */
    stationURL: string;
    /** Bearer `rwrun_…` token minted via the Station API. */
    stationToken: string;
}

export interface RunnerHandle {
    /** Per-test working dir holding the copied TOML + the daemon's data dir. */
    workDir: string;
    /** Captured stdout+stderr log file path; attach on failure. */
    logPath: string;
    /** Wait for the subprocess to exit (resolves on natural exit + SIGTERM). */
    waitForExit: () => Promise<number | null>;
    /** Graceful shutdown: SIGTERM then SIGKILL after grace. */
    stop: () => Promise<void>;
}

/**
 * Spawn the real `runwisp daemon` against the demo TOML, configured to point
 * at the Station. Resolves once the subprocess is launched (does NOT wait for
 * the daemon to finish its initial task sync; the caller polls the Station
 * REST for that).
 */
export function startRunner(opts: RunnerOptions): RunnerHandle {
    const binary = RUNNER_BINARY;

    const demoToml = process.env.RUNWISP_DEMO_TOML ?? DEFAULT_DEMO_TOML;
    if (!existsSync(demoToml)) {
        throw new Error(`Demo TOML not found at ${demoToml}. Set RUNWISP_DEMO_TOML to override.`);
    }

    const workDir = mkdtempSync(join(tmpdir(), `runwisp-e2e-${randomUUID().slice(0, 8)}-`));
    const tomlPath = join(workDir, "runwisp.toml");
    writeFileSync(tomlPath, readFileSync(demoToml, "utf-8"));

    const dataDir = join(workDir, "data");
    const logPath = join(workDir, "runwisp.log");
    const logStream: WriteStream = createWriteStream(logPath, { flags: "a" });

    const env: NodeJS.ProcessEnv = {
        ...process.env,
        RUNWISP_STATION_URL: opts.stationURL,
        RUNWISP_STATION_TOKEN: opts.stationToken,
        RUNWISP_STATION_ALLOW_INSECURE: "true",
        // The e2e needs Station dispatch to actually run deploy-migrate.
        RUNWISP_ALLOW: "station-defaults",
    };

    const child: ChildProcess = spawn(
        binary,
        [
            "station",
            "--no-tui",
            "-c",
            tomlPath,
            "--data",
            dataDir,
            "--host",
            "127.0.0.1",
            "--port",
            "0",
        ],
        {
            env,
            stdio: ["ignore", "pipe", "pipe"],
        },
    );
    child.stdout?.pipe(logStream);
    child.stderr?.pipe(logStream);

    let exitResolve: ((code: number | null) => void) | undefined;
    const exitPromise = new Promise<number | null>((resolve) => {
        exitResolve = resolve;
    });
    child.once("exit", (code) => {
        logStream.end();
        exitResolve?.(code);
    });

    return {
        workDir,
        logPath,
        waitForExit: () => exitPromise,
        async stop() {
            if (child.exitCode !== null || child.killed) {
                return;
            }
            child.kill("SIGTERM");
            const graceMs = 5_000;
            const winner = await Promise.race([
                exitPromise.then(() => "exited" as const),
                new Promise<"timeout">((resolve) => setTimeout(() => resolve("timeout"), graceMs)),
            ]);
            if (winner === "timeout" && !child.killed) {
                child.kill("SIGKILL");
                await exitPromise;
            }
        },
    };
}
