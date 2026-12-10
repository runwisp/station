/**
 * Base image definitions for the container execution system.
 *
 * Each family represents a common base image with its default tag,
 * package manager, and what runtimes come pre-installed.
 */

import type { BaseImageDef, BaseImageFamily } from "./types.js";

export const BASE_IMAGES: Record<BaseImageFamily, BaseImageDef> = {
    alpine: {
        family: "alpine",
        label: "Alpine",
        tag: "3",
        description: "Lightweight Linux (~5 MB). Great for simple scripts and CLI tools.",
        packageManager: "apk",
        builtinRuntimes: [],
    },
    ubuntu: {
        family: "ubuntu",
        label: "Ubuntu",
        tag: "24.04",
        description: "Full-featured Linux. Best when you need broad package availability.",
        packageManager: "apt",
        builtinRuntimes: ["bash"],
    },
    python: {
        family: "python",
        label: "Python",
        tag: "3-alpine",
        description:
            "Python 3 with pip on Alpine (~50 MB). For data processing, scripting, and ML workloads.",
        packageManager: "apk",
        builtinRuntimes: ["python3", "pip"],
    },
    node: {
        family: "node",
        label: "Node.js",
        tag: "22-alpine",
        description: "Node.js 22 LTS on Alpine (~70 MB). For JavaScript/TypeScript tasks.",
        packageManager: "apk",
        builtinRuntimes: ["node", "npm", "npx", "yarn"],
    },
    bun: {
        family: "bun",
        label: "Bun",
        tag: "1-alpine",
        dockerImage: "oven/bun",
        description: "Bun 1 runtime on Alpine (~90 MB). For fast JS/TS tasks.",
        packageManager: "apk",
        builtinRuntimes: ["bun"],
    },
    rust: {
        family: "rust",
        label: "Rust",
        tag: "1-alpine",
        description:
            "Rust stable with cargo on Alpine (~400 MB). For compiled, high-performance tasks.",
        packageManager: "apk",
        builtinRuntimes: ["rustc", "cargo"],
    },
    php: {
        family: "php",
        label: "PHP",
        tag: "8-cli-alpine",
        description: "PHP 8 CLI on Alpine (~30 MB). For PHP scripts and Composer-based tools.",
        packageManager: "apk",
        // No composer: the official PHP image doesn't ship it.
        builtinRuntimes: ["php"],
    },
    go: {
        family: "go",
        label: "Go",
        tag: "1-alpine",
        dockerImage: "golang",
        description: "Go latest stable on Alpine (~250 MB). For building and running Go programs.",
        packageManager: "apk",
        builtinRuntimes: ["go"],
    },
};

export const BASE_IMAGE_FAMILIES: BaseImageFamily[] = [
    "alpine",
    "ubuntu",
    "python",
    "node",
    "bun",
    "rust",
    "php",
    "go",
];

/** Get the full image reference for a base image family */
export function getImageRef(family: BaseImageFamily): string {
    const img = BASE_IMAGES[family];
    const imageName = img.dockerImage ?? img.family;
    return `${imageName}:${img.tag}`;
}
