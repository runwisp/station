/**
 * Types for the container execution system.
 *
 * The container execution is the primary & recommended way to run tasks.
 * It auto-assembles a Docker environment from a user's shell script,
 * detecting required packages and choosing the right base image.
 */

/** Supported base image families. Each maps to a distro + package manager. */
export type BaseImageFamily =
    "alpine" | "ubuntu" | "python" | "node" | "bun" | "rust" | "php" | "go";

/** Package manager used by a base image family */
export type PackageManager = "apk" | "apt";

export interface BaseImageDef {
    family: BaseImageFamily;
    label: string;
    tag: string;
    /**
     * Docker image name override. Defaults to `family` when absent.
     * Required when the registry name differs from the family (e.g. oven/bun).
     */
    dockerImage?: string;
    description: string;
    packageManager: PackageManager;
    /** Languages/runtimes pre-installed in this image */
    builtinRuntimes: string[];
}

/**
 * A detected tool or language from script analysis.
 * The analyzer returns an array of these.
 */
export interface DetectedFeature {
    /** Registry package key, e.g. "wget", "python3", "rust" */
    packageKey: string;
    /** Human-readable reason shown in the block, e.g. "Uses `wget` command" */
    reason: string;
}

export type { DockerfileBlock, PortMapping, VolumeMount } from "../../task-script-schema.js";
