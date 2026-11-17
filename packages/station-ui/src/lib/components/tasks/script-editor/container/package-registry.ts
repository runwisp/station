/**
 * Package registry: maps tool/language names to detection patterns
 * and installation instructions per package manager.
 *
 * Structured as a flat registry keyed by package name. Each entry has:
 * - detect: regex patterns to find usage in a shell script
 * - install: how to install on each package manager (apk, apt)
 * - label: human-readable name for the UI
 * - autoImage: if this package implies a specific base image family
 *
 * To add a new package, add an entry here.
 * To add a new base image: update base-images.ts and add install commands here.
 */

import type { BaseImageFamily, PackageManager } from "./types.js";

export interface PackageRegistryEntry {
    /** Human-readable label */
    label: string;
    /** Regex patterns matched against the script to detect usage */
    detect: RegExp[];
    /**
     * Install value per package manager. Two forms:
     * - **Package names** (e.g. `"wget"` or `"python3 py3-pip"`): the assembler batches
     *   these into a single `RUN apk add` / `RUN apt-get install` layer together with
     *   all other managed packages. This is the preferred form for standard packages.
     * - **Full command** (starts with `RUN `, contains `|` or `&&`): emitted verbatim as
     *   its own layer. Use only for complex installs (curl | sh scripts, etc.).
     */
    install: Partial<Record<PackageManager, string>>;
    /**
     * If detected, auto-select this base image family
     * (unless the user has overridden it).
     * Higher priority value wins when multiple are detected.
     */
    autoImage?: { family: BaseImageFamily; priority: number };
}

export const PACKAGE_REGISTRY: Record<string, PackageRegistryEntry> = {
    // ── CLI tools ─────────────────────────────────────────────
    wget: {
        label: "wget",
        detect: [/\bwget\s/],
        install: { apk: "wget", apt: "wget" },
    },
    curl: {
        label: "curl",
        detect: [/\bcurl\s/],
        install: { apk: "curl", apt: "curl" },
    },
    jq: {
        label: "jq",
        detect: [/\bjq\s/, /\bjq$/m],
        install: { apk: "jq", apt: "jq" },
    },
    git: {
        label: "git",
        detect: [
            /\bgit\s+(clone|pull|push|fetch|checkout|commit|init|log|diff|status|merge|rebase|tag|stash|remote)\b/,
        ],
        install: { apk: "git", apt: "git" },
    },
    rsync: {
        label: "rsync",
        detect: [/\brsync\s/],
        install: { apk: "rsync", apt: "rsync" },
    },
    tar: {
        label: "tar",
        detect: [/\btar\s+(x|c|t|z)/],
        install: { apk: "tar", apt: "tar" },
    },
    unzip: {
        label: "unzip",
        detect: [/\bunzip\s/],
        install: { apk: "unzip", apt: "unzip" },
    },
    make: {
        label: "make",
        detect: [/\bmake\b(?!\s*&&)/],
        install: { apk: "make", apt: "make" },
    },
    gcc: {
        label: "GCC (C compiler)",
        detect: [/\bgcc\s/, /\bg\+\+\s/],
        install: { apk: "gcc musl-dev", apt: "gcc" },
    },
    postgresql_client: {
        label: "PostgreSQL client",
        detect: [/\bpsql\s/, /\bpg_dump\b/, /\bpg_restore\b/],
        install: { apk: "postgresql-client", apt: "postgresql-client" },
    },
    mysql_client: {
        label: "MySQL client",
        detect: [/\bmysql\s/, /\bmysqldump\b/],
        install: { apk: "mysql-client", apt: "default-mysql-client" },
    },
    sqlite: {
        label: "SQLite",
        detect: [/\bsqlite3?\s/],
        install: { apk: "sqlite", apt: "sqlite3" },
    },
    redis_cli: {
        label: "Redis CLI",
        detect: [/\bredis-cli\b/],
        install: { apk: "redis", apt: "redis-tools" },
    },
    ffmpeg: {
        label: "FFmpeg",
        detect: [/\bffmpeg\s/, /\bffprobe\s/],
        install: { apk: "ffmpeg", apt: "ffmpeg" },
    },
    imagemagick: {
        label: "ImageMagick",
        detect: [/\bconvert\s/, /\bmagick\s/, /\bidentify\s/],
        install: { apk: "imagemagick", apt: "imagemagick" },
    },
    aws_cli: {
        label: "AWS CLI",
        detect: [/\baws\s/],
        install: { apk: "aws-cli", apt: "awscli" },
    },
    docker_cli: {
        label: "Docker CLI",
        detect: [/\bdocker\s+(build|run|push|pull|tag|exec|compose|ps|images)\b/],
        install: { apk: "docker-cli", apt: "docker.io" },
    },
    helm: {
        label: "Helm",
        detect: [/\bhelm\s+(install|upgrade|template|repo|package)\b/],
        install: {
            apk: "helm",
            // No native apt package; install via the official script
            apt: "RUN curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | bash",
        },
    },
    envsubst: {
        label: "envsubst",
        detect: [/\benvsubst\b/],
        install: { apk: "gettext", apt: "gettext-base" },
    },
    zip: {
        label: "zip",
        detect: [/\bzip\s/],
        install: { apk: "zip", apt: "zip" },
    },
    gnupg: {
        label: "GnuPG",
        detect: [/\bgpg\s/, /\bgpg2\s/],
        install: { apk: "gnupg", apt: "gnupg" },
    },
    ca_certificates: {
        label: "CA certificates",
        detect: [/\bupdate-ca-certificates\b/],
        install: { apk: "ca-certificates", apt: "ca-certificates" },
    },

    // ── Languages / runtimes ──────────────────────────────────
    python3: {
        label: "Python 3",
        detect: [/\bpython3?\s/, /\bpip3?\s+(install|freeze)\b/, /\.py\b/],
        install: { apk: "python3 py3-pip", apt: "python3 python3-pip" },
        autoImage: { family: "python", priority: 20 },
    },
    node: {
        label: "Node.js",
        detect: [/\bnode\s/, /\bnpm\s+(install|run|ci|start)\b/, /\bnpx\s/, /\.js\b/, /\.mjs\b/],
        install: { apk: "nodejs npm", apt: "nodejs npm" },
        autoImage: { family: "node", priority: 15 },
    },
    rust: {
        label: "Rust",
        detect: [/\bcargo\s+(build|run|test|install)\b/, /\brustc\s/],
        install: {
            apk: "rust cargo",
            // No small apt package; use the official rustup installer
            apt: "RUN curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh -s -- -y && . $HOME/.cargo/env",
        },
        autoImage: { family: "rust", priority: 50 },
    },
    php: {
        label: "PHP",
        detect: [/\bphp\s/, /\bcomposer\s+(install|require|update)\b/, /\.php\b/],
        install: { apk: "php83 php83-phar php83-mbstring php83-openssl", apt: "php-cli" },
        autoImage: { family: "php", priority: 35 },
    },
    go_lang: {
        label: "Go",
        detect: [/\bgo\s+(build|run|test|install|get|mod)\b/],
        install: { apk: "go", apt: "golang" },
        autoImage: { family: "go", priority: 40 },
    },
    ruby: {
        label: "Ruby",
        detect: [/\bruby\s/, /\bgem\s+(install|update)\b/, /\bbundle\s+(install|exec)\b/, /\.rb\b/],
        install: { apk: "ruby", apt: "ruby" },
    },
    perl: {
        label: "Perl",
        detect: [/\bperl\s/, /\.pl\b/],
        install: { apk: "perl", apt: "perl" },
    },
    java: {
        label: "Java (OpenJDK)",
        detect: [/\bjava\s/, /\bjavac\s/, /\bmvn\s/, /\bgradle\s/, /\.jar\b/],
        install: { apk: "openjdk17-jre", apt: "default-jre" },
    },
    dotnet: {
        label: ".NET",
        detect: [/\bdotnet\s+(build|run|test|publish)\b/],
        install: { apk: "dotnet8-runtime", apt: "dotnet-runtime-8.0" },
    },
    deno: {
        label: "Deno",
        detect: [/\bdeno\s+(run|task|compile|test)\b/],
        install: {
            apk: "RUN curl -fsSL https://deno.land/install.sh | sh",
            apt: "RUN curl -fsSL https://deno.land/install.sh | sh",
        },
    },
    bun_runtime: {
        label: "Bun",
        detect: [/\bbun\s+(run|install|i|build|test)\b/],
        install: {
            apk: "RUN curl -fsSL https://bun.sh/install | bash",
            apt: "RUN curl -fsSL https://bun.sh/install | bash",
        },
        autoImage: { family: "bun", priority: 10 },
    },
};

/** All registry keys sorted alphabetically */
export const PACKAGE_KEYS = Object.keys(PACKAGE_REGISTRY).sort();
