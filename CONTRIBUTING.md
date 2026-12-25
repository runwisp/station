# Contributing to RunWisp Station

Thanks for looking at the code. Station is [Fair Source](https://fair.io), under the [Fair Core License](LICENSE). Contributions are welcome, but they come with a license grant that lets PoppyCake relicense them. Read [License of contributions](#license-of-contributions) before you open a PR.

[AGENTS.md](AGENTS.md) is the map of the repo and the rules reviews enforce (no database imports in transport code, no polling loops, and so on). Read it before proposing anything significant. The daemon itself lives in [runwisp/runwisp](https://github.com/runwisp/runwisp); protocol changes start there.

## Build and run

You need Go 1.27.3+, Bun 1.4, Node 22.17+ and Podman or Docker (for the dev Postgres).

```sh
git clone https://github.com/runwisp/station
cd station
bun install
bunx moon run dev-setup   # once after clone; rerun when go.mod or bun.lock changes
bunx moon run dev         # station + dev Postgres on http://localhost:8787
```

Sign in as `dev@poppycake.eu` / `devdevdev`. The dev loop, hot reload, connecting a real daemon and the e2e suite are in [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md).

## Before you push

```sh
bunx moon run backend:build backend:test backend:lint
bun --filter @runwisp/dash check          # 0 errors, 0 warnings
bun --filter @runwisp/dash lint
bun --filter @runwisp/station-ui check
bun test ./apps/dash/src ./packages
npx prettier --write <changed Svelte/TS files>
```

If you changed SQL, REST handlers or daemon types, regenerate and commit the diff: `backend:gen-sqlc`, `dash:gen-api`, `backend:gen-daemon`.

## Pull requests

- One logical change per PR, branched off `main`.
- Every commit is signed off (see below).
- Call out anything users see (REST API, config, dashboard behaviour) in the PR description so it lands in [CHANGELOG.md](CHANGELOG.md).
- Security issues go to [SECURITY.md](SECURITY.md), not a public issue.

## License of contributions

Every commit in a PR needs a `Signed-off-by` line matching the commit author's email. `git commit -s` adds it; `git rebase --signoff main` fixes a branch that's missing it. CI fails without it.

By signing off a commit, you certify the [Developer Certificate of Origin 1.1](#developer-certificate-of-origin-11) below for that contribution and agree to the following terms.

1. You grant PoppyCake, s.r.o. and recipients of software distributed by PoppyCake a perpetual, worldwide, non-exclusive, no-charge, royalty-free, irrevocable copyright license to reproduce, prepare derivative works of, publicly display, publicly perform, sublicense and distribute your contribution and such derivative works, under any license terms PoppyCake chooses, including the Fair Core License, AGPL-3.0 and commercial licenses.
2. You grant PoppyCake, s.r.o. and recipients of software distributed by PoppyCake a perpetual, worldwide, non-exclusive, no-charge, royalty-free, irrevocable (except as stated in this section) patent license to make, have made, use, offer to sell, sell, import and otherwise transfer the software, where such license applies only to those patent claims licensable by you that are necessarily infringed by your contribution alone or by combination of your contribution with the software to which it was submitted. If any entity institutes patent litigation against you or any other entity (including a cross-claim or counterclaim in a lawsuit) alleging that your contribution, or the software to which you have contributed, constitutes direct or contributory patent infringement, then any patent licenses granted to that entity under these terms for that contribution or software terminate as of the date such litigation is filed.
3. You are legally entitled to grant these licenses. If your employer has rights to what you create, you have their permission to contribute it on these terms.
4. You keep your copyright. Where the DCO says "the open source license indicated in the file", read it as these terms.

Don't submit code you can't license this way, for example code copied from a GPL or AGPL project. The generated daemon protocol types in `apps/backend/internal/protocol/daemon` are Apache-2.0 and come from the daemon repo; change them there.

### Developer Certificate of Origin 1.1

```
Developer Certificate of Origin
Version 1.1

Copyright (C) 2004, 2006 The Linux Foundation and its contributors.

Everyone is permitted to copy and distribute verbatim copies of this
license document, but changing it is not allowed.


Developer's Certificate of Origin 1.1

By making a contribution to this project, I certify that:

(a) The contribution was created in whole or in part by me and I
    have the right to submit it under the open source license
    indicated in the file; or

(b) The contribution is based upon previous work that, to the best
    of my knowledge, is covered under an appropriate open source
    license and I have the right under that license to submit that
    work with modifications, whether created in whole or in part
    by me, under the same open source license (unless I am
    permitted to submit under a different license), as indicated
    in the file; or

(c) The contribution was provided directly to me by some other
    person who certified (a), (b) or (c) and I have not modified
    it.

(d) I understand and agree that this project and the contribution
    are public and that a record of the contribution (including all
    personal information I submit with it, including my sign-off) is
    maintained indefinitely and may be redistributed consistent with
    this project or the open source license(s) involved.
```
