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

/**
 * Strip comments and string literals from a shell script
 * to reduce false-positive detections.
 */
function stripComments(script: string): string {
    return script
        .split("\n")
        .map((line) => {
            const trimmed = line.trimStart();
            if (trimmed.startsWith("#!")) return line; // keep shebang
            if (trimmed.startsWith("#")) return ""; // remove comment lines
            // Remove inline comments (naive: doesn't handle # inside quotes)
            const hashIdx = line.indexOf(" #");
            if (hashIdx > 0) return line.slice(0, hashIdx);
            return line;
        })
        .join("\n");
}

/**
 * Analyze a shell script and return detected features.
 */
export function analyzeScript(script: string): DetectedFeature[] {
    if (!script.trim()) return [];

    const cleaned = stripComments(script);
    const features: DetectedFeature[] = [];

    for (const [key, entry] of Object.entries(PACKAGE_REGISTRY)) {
        for (const pattern of entry.detect) {
            if (pattern.test(cleaned)) {
                features.push({
                    packageKey: key,
                    reason: buildReason(key, entry, cleaned, pattern),
                });
                break; // one match per package is enough
            }
        }
    }

    return features;
}

function buildReason(
    key: string,
    entry: PackageRegistryEntry,
    _script: string,
    matchedPattern: RegExp,
): string {
    // Extract the first matched command for a concise reason
    const match = matchedPattern.exec(_script);
    if (match) {
        const cmd = match[0].trim().slice(0, 30);
        return `Detected \`${cmd}\` in script`;
    }
    return `Detected ${entry.label} usage`;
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
