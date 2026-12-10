/**
 * Script analyzer: parses a shell script and detects which tools,
 * languages, and features are used.
 *
 * Returns DetectedFeature[] which drives auto-package-installation
 * and auto-image-selection.
 *
 * Performance: all detection is synchronous regex matching.
 * Call this in a debounced effect (e.g. 300ms after last keystroke).
 */

import type { BaseImageFamily, DetectedFeature } from "./types.js";
import { PACKAGE_REGISTRY, type PackageRegistryEntry } from "./package-registry.js";
import { BASE_IMAGES } from "./base-images.js";

/** The interpreter a `#!` line names: `bash` for both `#!/bin/bash` and `#!/usr/bin/env bash`. */
function shebangInterpreter(script: string): string {
    if (!script.startsWith("#!")) return "";
    const words = script.slice(2).split("\n")[0].trim().split(/\s+/);
    const name = (word: string | undefined) => word?.split("/").pop() ?? "";
    if (name(words[0]) !== "env") return name(words[0]);
    return name(words.slice(1).find((w) => !w.startsWith("-") && !w.includes("=")));
}

/**
 * A line ending where a quoted string is run as a script: `sh -c`, `bash -ec`,
 * `su user -c` (also behind `xargs` or `find -exec`), `eval`, or the remote
 * command of `ssh host`.
 */
const RUNS_STRING =
    /(?:^|[\s;&|(])(?:(?:sh|bash|dash|ash|zsh|ksh|su)\b[^;&|\n]*\s-[a-z]*c|eval|ssh\b[^;&|\n]*)\s+$/;

/**
 * Reduce a shell script to the text that runs as commands, so a word inside a
 * comment, quoted string or heredoc body (`echo "node is up"`) isn't taken for
 * a command. Command substitutions inside double quotes stay (`"$(jq ...)"`
 * runs jq) and start a command, like backticks, and so does a string handed to
 * a shell to run (`sh -c '...'`, see RUNS_STRING). Naive by design: not a shell
 * parser, it only has to be good enough for detection.
 */
export function codeOnly(script: string): string {
    let i = 0;
    const heredocs: { tag: string; dash: boolean }[] = [];

    const skipHeredocBodies = () => {
        for (const { tag, dash } of heredocs.splice(0)) {
            while (i < script.length) {
                const end = script.indexOf("\n", i);
                const line = script.slice(i, end < 0 ? script.length : end);
                i = end < 0 ? script.length : end + 1;
                if ((dash ? line.replace(/^\t+/, "") : line).trimEnd() === tag) break;
            }
        }
    };

    // Code until the end, or until the `)` closing a `$(` when `nested`.
    const code = (nested: boolean): string => {
        let out = "";
        let depth = 0;
        while (i < script.length) {
            const ch = script[i];
            if (ch === "\\") {
                out += " ";
                i += 2;
            } else if (
                (ch === "'" || ch === '"') &&
                RUNS_STRING.test(out.slice(out.lastIndexOf("\n") + 1))
            ) {
                const end = closingQuote(ch);
                out += `;${codeOnly(script.slice(i + 1, end))};`;
                i = end + 1;
            } else if (ch === "'") {
                i = closingQuote(ch) + 1;
                out += " ";
            } else if (ch === '"') {
                i++;
                out += ` ${doubleQuoted()} `;
            } else if (ch === "`") {
                out += ";";
                i++;
            } else if (ch === "#" && (i === 0 || /[\s;&|()]/.test(script[i - 1]))) {
                const end = script.indexOf("\n", i);
                i = end < 0 ? script.length : end;
            } else if (ch === "\n") {
                out += ch;
                i++;
                skipHeredocBodies();
            } else if (script.startsWith("<<", i) && script[i + 2] !== "<") {
                const m = /^<<(-?)\s*(['"]?)([A-Za-z_][\w.-]*)\2/.exec(script.slice(i));
                if (m) heredocs.push({ tag: m[3], dash: m[1] === "-" });
                out += " ";
                i += m ? m[0].length : 2;
            } else {
                if (ch === "(") depth++;
                if (ch === ")" && depth-- === 0 && nested) {
                    i++;
                    return out;
                }
                out += ch;
                i++;
            }
        }
        return out;
    };

    // Index of the quote closing the one at i (the script's end if unclosed).
    const closingQuote = (quote: string): number => {
        let j = i + 1;
        while (j < script.length && script[j] !== quote)
            j += quote === '"' && script[j] === "\\" ? 2 : 1;
        return Math.min(j, script.length);
    };

    // Drops a double-quoted string's text, keeping its command substitutions.
    const doubleQuoted = (): string => {
        let out = "";
        while (i < script.length && script[i] !== '"') {
            if (script[i] === "\\") i += 2;
            else if (script.startsWith("$(", i)) {
                i += 2;
                out += `(${code(true)})`;
            } else i++;
        }
        i++;
        return out;
    };

    return `${shebangInterpreter(script)}\n${code(false)}`;
}

/**
 * Analyze a shell script and return detected features.
 */
export function analyzeScript(script: string): DetectedFeature[] {
    if (!script.trim()) return [];

    const cleaned = codeOnly(script.replace(/\r\n/g, "\n"));
    const features: DetectedFeature[] = [];

    for (const [key, entry] of Object.entries(PACKAGE_REGISTRY)) {
        for (const pattern of entry.detect) {
            const match = pattern.exec(cleaned);
            if (match) {
                features.push({ packageKey: key, reason: buildReason(entry, match) });
                break; // one match per package is enough
            }
        }
    }

    return features;
}

function buildReason(entry: PackageRegistryEntry, match: RegExpExecArray): string {
    const cmd = (match[1] ?? match[0]).trim().slice(0, 30);
    return cmd ? `Detected \`${cmd}\` in script` : `Detected ${entry.label} usage`;
}

/**
 * Given detected features, suggest the best base image family.
 * Returns undefined if no language/runtime was detected (stays on current or default).
 */
export function suggestBaseImage(features: DetectedFeature[]): BaseImageFamily | undefined {
    let best: { family: BaseImageFamily; priority: number } | undefined;

    for (const feature of features) {
        const entry = PACKAGE_REGISTRY[feature.packageKey];
        if (!entry?.autoImage) continue;
        if (!best || entry.autoImage.priority > best.priority) {
            best = entry.autoImage;
        }
    }

    return best?.family;
}

/**
 * Filter out packages that are already built into the chosen base image.
 * e.g. if baseImage is "python", don't install python3.
 */
export function filterBuiltinPackages(
    features: DetectedFeature[],
    baseImageFamily: BaseImageFamily,
): DetectedFeature[] {
    const image = BASE_IMAGES[baseImageFamily];
    const builtins = new Set(image.builtinRuntimes);

    return features.filter((f) => {
        const entry = PACKAGE_REGISTRY[f.packageKey];
        if (!entry) return true;
        // If this package's auto-image matches the selected image,
        // the runtime is already available
        if (entry.autoImage?.family === baseImageFamily) return false;
        // Check explicit builtins
        if (builtins.has(f.packageKey)) return false;
        return true;
    });
}
