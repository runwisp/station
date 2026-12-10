import { expect, test } from "bun:test";
import { analyzeScript, suggestBaseImage } from "./script-analyzer.js";

const keys = (script: string) => analyzeScript(script).map((f) => f.packageKey);

test("words in strings, comments, heredocs and arguments are not commands", () => {
    const script = [
        "#!/bin/sh",
        'echo "node $(hostname) is up"',
        "kubectl get node x",
        "curl -fsS https://example.com/app.js",
        "wget -q https://example.com/wp-cron.php",
        'echo "make sure the job ran"',
        "cd /src/make-tools",
        "echo 'convert to UTC'; echo \"identify yourself\"",
        'echo "aws credentials missing"',
        "ping shop.example.pl",
        "ls *.rb",
        "# python3 used to run here",
        "cat <<'EOF' > /tmp/notes",
        "ruby and perl live here",
        "EOF",
    ].join("\n");
    expect(keys(script).sort()).toEqual(["curl", "kubectl", "wget"]);
    expect(suggestBaseImage(analyzeScript(script))).toBeUndefined();
});

test("a # inside a string doesn't hide the rest of the line", () => {
    expect(keys('echo "a #b"; jq .x f.json')).toEqual(["jq"]);
});

test("command substitutions inside strings still run", () => {
    expect(keys('V="$(jq -r .v package.json)"')).toEqual(["jq"]);
    expect(keys("echo `git rev-parse HEAD`")).toEqual(["git"]);
});

test("detects a command word with any subcommand or flag", () => {
    const cases: [string, string][] = [
        ["git -C dir pull", "git"],
        ["git --version", "git"],
        ["go version", "go_lang"],
        ["tar -xzf a.tgz", "tar"],
        ["npm test", "node"],
        ["yarn build", "yarn"],
        ["pnpm i", "pnpm"],
        ["cargo fmt --check", "rust"],
        ["composer dump-autoload", "composer"],
        ["docker logs web", "docker_cli"],
        ["bunx prettier .", "bun_runtime"],
        ["deno fmt", "deno"],
        ["openssl rand -hex 8", "openssl"],
        ["kubectl apply -f k.yml", "kubectl"],
        ["rsync -a dist/ deploy@web1:/srv/app", "openssh"],
        ["git clone git@github.com:org/repo.git", "openssh"],
        ["ssh host uptime", "openssh"],
        ["g++ a.cpp", "gcc"],
        ["dotnet --list-sdks", "dotnet"],
        ["mvn -q package", "maven"],
        ["./manage.py migrate", "python3"],
        ["if [ -f x ]; then jq . x; fi", "jq"],
        ["sudo FOO=1 /usr/bin/node app.js", "node"],
        ["ls | xargs zip out.zip", "zip"],
    ];
    for (const [script, key] of cases) expect(keys(script)).toContain(key);
});

test("shebang interpreters count as commands", () => {
    expect(keys("#!/bin/bash\necho hi")).toEqual(["bash"]);
    expect(keys("#!/usr/bin/env bash\necho hi")).toEqual(["bash"]);
    expect(keys("#!/usr/bin/env bun\nconsole.log(1)")).toEqual(["bun_runtime"]);
    expect(keys("#!/bin/sh\necho hi")).toEqual([]);
    expect(keys("echo hi\nbash -c 'echo nested'")).toEqual(["bash"]);
});

test("CRLF scripts are analyzed like LF ones", () => {
    expect(keys("#!/bin/bash\r\njq . f\r\n").sort()).toEqual(["bash", "jq"]);
});
