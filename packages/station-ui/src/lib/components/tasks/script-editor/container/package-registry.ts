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
    /**
     * Regex patterns matched against the script to detect usage. The analyzer
     * matches them against the script with comments, quoted strings and heredoc
     * bodies removed; build them with `cmd` so they only fire on a command word.
     */
    detect: RegExp[];
    /**
     * Install value per package manager. Two forms:
     * - **Package names** (e.g. `"wget"` or `"python3 py3-pip"`): the assembler batches
     *   these into a single `RUN apk add` / `RUN apt-get install` layer together with
     *   all other managed packages. This is the preferred form for standard packages.
     * - **Full command** (starts with `RUN `, may span several Dockerfile lines): emitted
     *   verbatim as its own layer. Use only when names alone can't do it (an ENV is
     *   needed, or there is no package and an installer has to run).
     * A package manager left out means the package can't be installed there.
     */
    install: Partial<Record<PackageManager, string>>;
    /**
     * If detected, auto-select this base image family
     * (unless the user has overridden it).
     * Higher priority value wins when multiple are detected.
     */
    autoImage?: { family: BaseImageFamily; priority: number };
}

/**
 * Where a command word can start: a line start, after `;` `&` `|` `(` `{` `!`
 * (the analyzer turns backticks into `;`), or after a keyword or wrapper that
 * runs the next word. Leading `VAR=value` assignments and a path are skipped.
 */
const COMMAND_START = String.raw`(?:^|[;&|({!]|(?:^|[\s;&|(])(?:if|then|else|elif|do|while|until|time|exec|sudo|env|nohup|xargs)\s)\s*(?:\w+=\S*\s+)*(?:[\w.~/-]*/)?`;

/**
 * Matches one of `names` (regex alternatives) used as a command. Group 1 is the
 * command word; `rest` must follow it on the same line when given.
 */
export function cmd(names: string, rest = String.raw`(?=[\s;&|)]|$)`): RegExp {
    return new RegExp(`${COMMAND_START}(${names})${rest}`, "m");
}

/**
 * The command installing `packages`. apt refreshes its lists and always adds
 * CA certificates: --no-install-recommends skips them otherwise, and then every
 * HTTPS download (curl, wget, git, installers) fails on Ubuntu. The apt line is
 * self-contained, so a block the user edits still builds on its own.
 */
export function installCommand(pm: PackageManager, packages: string): string {
    return pm === "apk"
        ? `apk add --no-cache ${packages}`
        : `apt-get update && apt-get install -y --no-install-recommends ca-certificates ${packages} && rm -rf /var/lib/apt/lists/*`;
}

/**
 * Installs curl and `prereqs`, downloads an install script to /tmp/install.sh,
 * then runs `run`. Never `curl | sh`: without pipefail a failed download
 * installs nothing and the build still passes.
 */
function scriptInstall(pm: PackageManager, prereqs: string, url: string, run: string): string {
    return `RUN ${installCommand(pm, `curl ${prereqs}`.trim())} && curl -fsSL ${url} -o /tmp/install.sh && ${run} && rm /tmp/install.sh`;
}

export const PACKAGE_REGISTRY: Record<string, PackageRegistryEntry> = {
    // ── CLI tools ─────────────────────────────────────────────
    bash: {
        label: "Bash",
        // The analyzer turns a `#!/bin/bash` shebang into a `bash` command line.
        detect: [cmd("bash")],
        install: { apk: "bash", apt: "bash" },
    },
    wget: {
        label: "wget",
        detect: [cmd("wget")],
        install: { apk: "wget", apt: "wget" },
    },
    curl: {
        label: "curl",
        detect: [cmd("curl")],
        install: { apk: "curl", apt: "curl" },
    },
    jq: {
        label: "jq",
        detect: [cmd("jq")],
        install: { apk: "jq", apt: "jq" },
    },
    git: {
        label: "git",
        detect: [cmd("git")],
        install: { apk: "git", apt: "git" },
    },
    openssh: {
        label: "SSH client",
        detect: [
            cmd("ssh|scp|sftp|ssh-keyscan|ssh-keygen|ssh-add|ssh-agent"),
            // rsync to host:path, git over user@host:repo
            cmd("rsync", String.raw`\b[^\n;&|]*\s(?:[\w.-]+@)?[\w.-]+:(?!//)`),
            cmd("git", String.raw`\b[^\n;&|]*\s[\w.-]+@[\w.-]+:`),
        ],
        install: { apk: "openssh-client", apt: "openssh-client" },
    },
    openssl: {
        label: "OpenSSL",
        detect: [cmd("openssl")],
        install: { apk: "openssl", apt: "openssl" },
    },
    rsync: {
        label: "rsync",
        detect: [cmd("rsync")],
        install: { apk: "rsync", apt: "rsync" },
    },
    tar: {
        label: "tar",
        detect: [cmd("tar")],
        install: { apk: "tar", apt: "tar" },
    },
    unzip: {
        label: "unzip",
        detect: [cmd("unzip")],
        install: { apk: "unzip", apt: "unzip" },
    },
    make: {
        label: "make",
        detect: [cmd("make")],
        install: { apk: "make", apt: "make" },
    },
    gcc: {
        label: "C/C++ build tools",
        detect: [cmd(String.raw`gcc|g\+\+|cc|c\+\+`)],
        // gcc alone has no g++, and on Ubuntu no libc headers/crt files.
        install: { apk: "build-base", apt: "build-essential" },
    },
    postgresql_client: {
        label: "PostgreSQL client",
        detect: [cmd("psql|pg_dump|pg_dumpall|pg_restore")],
        install: { apk: "postgresql-client", apt: "postgresql-client" },
    },
    mysql_client: {
        label: "MySQL client",
        detect: [cmd("mysql|mysqldump|mysqladmin")],
        install: { apk: "mysql-client", apt: "default-mysql-client" },
    },
    sqlite: {
        label: "SQLite",
        detect: [cmd("sqlite3?")],
        install: { apk: "sqlite", apt: "sqlite3" },
    },
    redis_cli: {
        label: "Redis CLI",
        detect: [cmd("redis-cli")],
        install: { apk: "redis", apt: "redis-tools" },
    },
    ffmpeg: {
        label: "FFmpeg",
        detect: [cmd("ffmpeg|ffprobe")],
        install: { apk: "ffmpeg", apt: "ffmpeg" },
    },
    imagemagick: {
        label: "ImageMagick",
        detect: [cmd("convert|magick|identify|mogrify|montage")],
        install: { apk: "imagemagick", apt: "imagemagick" },
    },
    aws_cli: {
        label: "AWS CLI",
        detect: [cmd("aws")],
        install: {
            apk: "aws-cli",
            // Ubuntu 24.04 has no awscli package; use the official v2 bundle.
            apt: `RUN ${installCommand("apt", "curl unzip")} && curl -fsSL "https://awscli.amazonaws.com/awscli-exe-linux-$(uname -m).zip" -o /tmp/awscli.zip && unzip -q /tmp/awscli.zip -d /tmp && /tmp/aws/install && rm -rf /tmp/aws /tmp/awscli.zip`,
        },
    },
    docker_cli: {
        label: "Docker CLI",
        detect: [cmd("docker")],
        install: { apk: "docker-cli", apt: "docker.io" },
    },
    kubectl: {
        label: "kubectl",
        detect: [cmd("kubectl")],
        install: {
            apk: "kubectl",
            // Not in Ubuntu's archive; fetch the official binary.
            apt: `RUN ${installCommand("apt", "curl")} && curl -fsSLo /usr/local/bin/kubectl "https://dl.k8s.io/release/$(curl -fsSL https://dl.k8s.io/release/stable.txt)/bin/linux/$(dpkg --print-architecture)/kubectl" && chmod +x /usr/local/bin/kubectl`,
        },
    },
    helm: {
        label: "Helm",
        detect: [cmd("helm")],
        install: {
            apk: "helm",
            // No native apt package; install via the official script
            apt: scriptInstall(
                "apt",
                "",
                "https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3",
                "bash /tmp/install.sh",
            ),
        },
    },
    envsubst: {
        label: "envsubst",
        detect: [cmd("envsubst")],
        install: { apk: "gettext", apt: "gettext-base" },
    },
    zip: {
        label: "zip",
        detect: [cmd("zip")],
        install: { apk: "zip", apt: "zip" },
    },
    gnupg: {
        label: "GnuPG",
        detect: [cmd("gpg2?")],
        install: { apk: "gnupg", apt: "gnupg" },
    },
    ca_certificates: {
        label: "CA certificates",
        detect: [cmd("update-ca-certificates")],
        install: { apk: "ca-certificates", apt: "ca-certificates" },
    },

    // ── Languages / runtimes ──────────────────────────────────
    python3: {
        label: "Python 3",
        detect: [cmd(String.raw`python3?(?:\.\d+)?|pip3?`), cmd(String.raw`[\w.~/-]*\.py`)],
        // Distro Python is "externally managed" (PEP 668): pip refuses to
        // install without this. A container is the environment, so allow it.
        install: {
            apk: `RUN ${installCommand("apk", "python3 py3-pip")}\nENV PIP_BREAK_SYSTEM_PACKAGES=1`,
            apt: `RUN ${installCommand("apt", "python3 python3-pip python-is-python3")}\nENV PIP_BREAK_SYSTEM_PACKAGES=1`,
        },
        autoImage: { family: "python", priority: 20 },
    },
    node: {
        label: "Node.js",
        detect: [cmd("node|nodejs|npm|npx|yarn|pnpm"), cmd(String.raw`[\w.~/-]*\.m?js`)],
        install: { apk: "nodejs npm", apt: "nodejs npm" },
        autoImage: { family: "node", priority: 15 },
    },
    // yarn and pnpm come after node: their npm install needs node's packages
    // installed first (the batched install layer is flushed before them).
    yarn: {
        label: "Yarn",
        detect: [cmd("yarn")],
        install: { apk: "RUN npm install -g yarn", apt: "RUN npm install -g yarn" },
    },
    pnpm: {
        label: "pnpm",
        detect: [cmd("pnpm")],
        install: { apk: "RUN npm install -g pnpm", apt: "RUN npm install -g pnpm" },
    },
    rust: {
        label: "Rust",
        detect: [cmd("cargo|rustc|rustup")],
        install: {
            apk: "rust cargo",
            // No small apt package; use the official rustup installer. It
            // links with the system C toolchain.
            apt: `${scriptInstall("apt", "gcc libc6-dev", "https://sh.rustup.rs", "sh /tmp/install.sh -y --profile minimal")}\nENV PATH=/root/.cargo/bin:$PATH`,
        },
        autoImage: { family: "rust", priority: 50 },
    },
    php: {
        label: "PHP",
        detect: [cmd("php"), cmd(String.raw`[\w.~/-]*\.php`)],
        // Unversioned names resolve to Alpine's current default PHP (php85 on
        // 3.25), so they survive the php8x renames between Alpine releases.
        install: { apk: "php php-phar php-mbstring php-openssl", apt: "php-cli" },
        autoImage: { family: "php", priority: 35 },
    },
    composer: {
        label: "Composer",
        detect: [cmd("composer")],
        // Both packages pull in PHP and the extensions Composer needs.
        install: { apk: "composer", apt: "composer" },
        // No autoImage: the PHP image doesn't ship Composer, and an autoImage
        // match counts as built in (see filterBuiltinPackages).
    },
    go_lang: {
        label: "Go",
        detect: [cmd("go|gofmt")],
        install: { apk: "go", apt: "golang" },
        autoImage: { family: "go", priority: 40 },
    },
    ruby: {
        label: "Ruby",
        detect: [cmd("ruby|gem|bundle|bundler|irb|rake"), cmd(String.raw`[\w.~/-]*\.rb`)],
        install: { apk: "ruby ruby-bundler", apt: "ruby ruby-bundler" },
    },
    perl: {
        label: "Perl",
        detect: [cmd("perl"), cmd(String.raw`[\w.~/-]*\.pl`)],
        install: { apk: "perl", apt: "perl" },
    },
    java: {
        label: "Java (OpenJDK)",
        detect: [cmd("java|javac|jar|gradlew")],
        // A JDK, not a JRE: scripts that run java usually build too.
        install: { apk: "openjdk21-jdk", apt: "default-jdk-headless" },
    },
    maven: {
        label: "Maven",
        detect: [cmd("mvn")],
        install: { apk: "maven", apt: "maven" },
    },
    gradle: {
        label: "Gradle",
        // `./gradlew` brings its own Gradle and needs only the JDK (java entry).
        detect: [cmd("gradle")],
        install: {
            apk: "gradle",
            // Ubuntu's gradle is 4.4, too old for its JDK 21: use the official
            // distribution, pinned to Alpine's 8.14 line.
            apt: `RUN ${installCommand("apt", "default-jdk-headless curl unzip")} && curl -fsSL https://services.gradle.org/distributions/gradle-8.14.8-bin.zip -o /tmp/gradle.zip && unzip -q /tmp/gradle.zip -d /opt && ln -s /opt/gradle-8.14.8/bin/gradle /usr/local/bin/gradle && rm /tmp/gradle.zip`,
        },
    },
    dotnet: {
        label: ".NET SDK",
        detect: [cmd("dotnet")],
        // The SDK: build/test/publish/new need it, and it runs apps too.
        install: { apk: "dotnet10-sdk", apt: "dotnet-sdk-10.0" },
    },
    deno: {
        label: "Deno",
        detect: [cmd("deno")],
        install: {
            apk: "deno",
            apt: scriptInstall(
                "apt",
                "unzip",
                "https://deno.land/install.sh",
                "DENO_INSTALL=/usr/local sh /tmp/install.sh",
            ),
        },
    },
    bun_runtime: {
        label: "Bun",
        detect: [cmd("bun|bunx")],
        // No Alpine package; the installer picks the musl build there.
        install: {
            apk: scriptInstall(
                "apk",
                "bash unzip libstdc++ libgcc",
                "https://bun.sh/install",
                "BUN_INSTALL=/usr/local bash /tmp/install.sh",
            ),
            apt: scriptInstall(
                "apt",
                "unzip",
                "https://bun.sh/install",
                "BUN_INSTALL=/usr/local bash /tmp/install.sh",
            ),
        },
        autoImage: { family: "bun", priority: 10 },
    },
};

/** All registry keys sorted alphabetically */
export const PACKAGE_KEYS = Object.keys(PACKAGE_REGISTRY).sort();
