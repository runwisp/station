/**
 * Dockerfile blocks: creates them from detected packages, merges a new
 * detection pass into the existing blocks (pinned and edited ones survive),
 * and assembles the final Dockerfile.
 */

import type { BaseImageFamily, DetectedFeature, DockerfileBlock } from "./types.js";
import { PACKAGE_REGISTRY } from "./package-registry.js";
import { BASE_IMAGES, getImageRef } from "./base-images.js";
import { filterBuiltinPackages } from "./script-analyzer.js";

type PackageInstall = Pick<DockerfileBlock, "label" | "dockerfile" | "managedPackages">;

/**
 * The install block content for a registry package on a base image family, or
 * null when the package is unknown or has no install for that package manager.
 * A full command (starting with RUN) is emitted verbatim; package names get a
 * preview command and are batched into one install layer by assembleDockerfile.
 */
export function packageInstall(
    packageKey: string,
    baseImageFamily: BaseImageFamily,
): PackageInstall | null {
    const entry = PACKAGE_REGISTRY[packageKey];
    if (!entry) return null;

    const pm = BASE_IMAGES[baseImageFamily].packageManager;
    const install = entry.install[pm];
    if (!install) return null;

    const label = `Install ${entry.label}`;
    if (install.trimStart().startsWith("RUN ")) return { label, dockerfile: install };

    const dockerfile =
        pm === "apk"
            ? `apk add --no-cache ${install}`
            : `apt-get install -y --no-install-recommends ${install}`;
    return { label, dockerfile, managedPackages: { [pm]: install } };
}

function createBlockForPackage(
    feature: DetectedFeature,
    baseImageFamily: BaseImageFamily,
): DockerfileBlock | null {
    const install = packageInstall(feature.packageKey, baseImageFamily);
    if (!install) return null;
    return {
        id: `pkg-${feature.packageKey}`,
        reason: feature.reason,
        enabled: true,
        autoDetected: true,
        modified: false,
        pinned: false,
        ...install,
    };
}

function reconcileAutoDetectedBlock(
    block: DockerfileBlock,
    featureMap: Map<string, DetectedFeature>,
    baseImageFamily: BaseImageFamily,
): DockerfileBlock | null {
    const packageKey = block.id.replace(/^pkg-/, "");
    const feature = featureMap.get(packageKey);

    if (feature) {
        if (block.modified) return { ...block, reason: feature.reason };
        const fresh = createBlockForPackage(feature, baseImageFamily);
        return fresh ? { ...fresh, enabled: block.enabled, pinned: block.pinned } : block;
    }
    if (block.pinned || block.modified) {
        return { ...block, reason: `${block.reason} (no longer detected in script)` };
    }
    return null;
}

/**
 * Reconcile detected features with existing blocks.
 *
 * Rules:
 * 1. New detection → add block (enabled, autoDetected)
 * 2. Detection still present → keep block, update reason if not modified
 * 3. Detection removed + block NOT pinned/modified → remove block
 * 4. Detection removed + block IS pinned or modified → keep block, mark as no longer auto-detected
 * 5. User-added blocks (not autoDetected) → always keep
 */
export function reconcileBlocks(
    currentBlocks: DockerfileBlock[],
    features: DetectedFeature[],
    baseImageFamily: BaseImageFamily,
): DockerfileBlock[] {
    const relevantFeatures = filterBuiltinPackages(features, baseImageFamily);
    const featureMap = new Map(relevantFeatures.map((f) => [f.packageKey, f]));
    const result: DockerfileBlock[] = [];
    const processedKeys = new Set<string>();

    for (const block of currentBlocks) {
        if (!block.autoDetected) {
            result.push(block);
            continue;
        }

        processedKeys.add(block.id.replace(/^pkg-/, ""));
        const reconciled = reconcileAutoDetectedBlock(block, featureMap, baseImageFamily);
        if (reconciled) result.push(reconciled);
    }

