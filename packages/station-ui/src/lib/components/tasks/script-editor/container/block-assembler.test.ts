import { expect, test } from "bun:test";
import { analyzeScript } from "./script-analyzer.js";
import { assembleDockerfile, packageInstall, reconcileBlocks } from "./block-assembler.js";
import type { DockerfileBlock } from "./types.js";

const handAdded = (key: string): DockerfileBlock => ({
    id: `pkg-${key}`,
    reason: "Manually added",
    enabled: true,
    autoDetected: false,
    modified: false,
    pinned: true,
    ...packageInstall(key, "alpine")!,
});

test("a hand-added package the script also uses stays one block", () => {
    const blocks = reconcileBlocks([handAdded("jq")], analyzeScript("jq . f.json"), "alpine");
    expect(blocks.map((b) => b.id)).toEqual(["pkg-jq"]);
    expect(blocks[0].autoDetected).toBe(false);
});

test("duplicate ids from older saves collapse to one", () => {
    const jq = handAdded("jq");
    const blocks = reconcileBlocks([jq, { ...jq, autoDetected: true }], [], "alpine");
    expect(blocks.map((b) => b.id)).toEqual(["pkg-jq"]);
});

test("package blocks follow a package manager switch; edited ones don't", () => {
    const edited: DockerfileBlock = {
        ...handAdded("curl"),
        dockerfile: "apk add --no-cache curl-dev",
        modified: true,
    };
    const custom: DockerfileBlock = { ...handAdded("jq"), id: "user-1", dockerfile: "RUN true" };
    const detected = reconcileBlocks([], analyzeScript("git pull"), "alpine");
    const blocks = reconcileBlocks(
        [handAdded("jq"), edited, custom, ...detected],
        analyzeScript("git pull"),
        "ubuntu",
    );
    const byId = Object.fromEntries(blocks.map((b) => [b.id, b]));
    expect(byId["pkg-jq"].managedPackages).toEqual({ apt: "jq" });
    expect(byId["pkg-git"].managedPackages).toEqual({ apt: "git" });
    expect(byId["pkg-curl"].dockerfile).toBe("apk add --no-cache curl-dev");
    expect(byId["user-1"].dockerfile).toBe("RUN true");

    const dockerfile = assembleDockerfile("ubuntu", blocks, "#!/bin/sh\njq . f; git pull");
    expect(dockerfile).not.toContain("apk add --no-cache jq");
    expect(dockerfile).toContain(
        "apt-get install -y --no-install-recommends ca-certificates jq &&",
    );
});

test("a block's apt line builds on its own once edited", () => {
    const [jq] = reconcileBlocks([], analyzeScript("jq . f"), "ubuntu");
    expect(jq.dockerfile).toStartWith("apt-get update && ");
    const edited = jq.dockerfile.replace(" jq ", " jq moreutils ");
    const dockerfile = assembleDockerfile(
        "ubuntu",
        [{ ...jq, dockerfile: edited, modified: true }],
        "jq . f",
    );
    expect(dockerfile).toContain(`RUN ${edited}`);
});

test("CMD always runs the script, through /bin/sh when it has no shebang", () => {
    expect(assembleDockerfile("alpine", [], "#!/bin/sh\necho hi")).toContain(
        'CMD ["/task/script.sh"]',
    );
    for (const script of ["echo hi", ""]) {
        expect(assembleDockerfile("alpine", [], script)).toContain(
            'CMD ["/bin/sh", "/task/script.sh"]',
        );
    }
});

test("CRLF scripts get their carriage returns stripped", () => {
    const sed = String.raw`RUN sed -i 's/\r$//' /task/script.sh`;
    expect(assembleDockerfile("alpine", [], "#!/bin/sh\r\necho hi\r\n")).toContain(sed);
    expect(assembleDockerfile("alpine", [], "#!/bin/sh\necho hi\n")).not.toContain(sed);
});

test("bash is installed on Alpine images and built into Ubuntu", () => {
    const features = analyzeScript("#!/bin/bash\necho hi");
    expect(reconcileBlocks([], features, "node").map((b) => b.id)).toEqual(["pkg-bash"]);
    expect(reconcileBlocks([], features, "ubuntu")).toEqual([]);
});
