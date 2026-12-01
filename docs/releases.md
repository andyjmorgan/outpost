# Releases and agent updates

## How a version is made

Every push to `main` that changes code runs `.github/workflows/ci.yml`: gofmt, `go vet`,
`go test ./...`, the web typecheck, build and unit tests, and the browser tests in Chromium.
When all of it passes, the same run publishes a GitHub Release. Nobody tags anything.

The version is `v0.1.<commits on main>`: `v0.1.$(git rev-list --count HEAD)` gives the same
answer on any checkout. It only ever grows, and a run that finishes after a newer release exists
publishes nothing. Pushes that touch only `*.md` or `docs/` make no release. To start a new line
(`v0.2.x`), change `VERSION_BASE` in the workflow.

A release carries:

- `outpost-host-{linux,darwin}-{amd64,arm64}`: the agent
- `outpost-linux-amd64` and `outpost-web.tar.gz`: the server and the web client it serves
- `SHA256SUMS`: a SHA-256 of each of the above

Releases hold binaries only. The server image is built from the `Dockerfile` with
`--build-arg VERSION=v0.1.N`, which stamps the same version into the server, the agents it
serves under `/download/`, and the `VERSION` file beside them in the image (`/downloads/VERSION`).

## How the agent updates

A release build of `outpost-host` checks for something newer about 45 seconds after it starts
and then every four hours, give or take 20%. When there is, it

1. waits until no session is in the middle of a turn (for up to 12 hours; a session waiting on
   you does not count),
2. downloads the binary for its platform to a temporary file beside itself,
3. checks its SHA-256 against the published one, and that it starts and reports the expected version,
4. renames it over the running binary and restarts into it, in place, under the same service.

Sessions carry on after the restart. It never installs an older or equal version, and a
development build (version `dev`, or a commit hash) never updates itself.

    outpost-host update --check    # is there something newer?
    outpost-host update            # install it now and restart the service
    outpost-host status            # the "updates:" line says what happened last

### Where updates come from

By default the agent follows the server it is enrolled with: `GET /api/v1/agent/latest` on the
server lists the version and SHA-256 of the agent binaries it ships, and the agent downloads
from `/download/…` as the install script does. A machine therefore runs what its server was
deployed with, and needs no token. Deploying a newer server image updates every machine.

The agent can read GitHub Releases directly instead:

    OUTPOST_UPDATE_SOURCE=github           # set before `outpost-host install`
    OUTPOST_UPDATE_REPO=owner/name         # default andyjmorgan/outpost

While the repository is private this needs a token that can read it, in
`~/.config/outpost-host/github-token` (mode 0600) or `OUTPOST_UPDATE_GITHUB_TOKEN`. A public
repository needs none.

Either way the checksum comes from the same place as the binary: it catches a damaged download,
not a dishonest source. Whoever controls the source can run code on the machines that follow it.
Releases are not signed yet.

### Turning it off

    OUTPOST_UPDATE=off outpost-host install    # the service keeps the setting
    outpost-host run --no-update               # in the foreground

Updates are fetched over https only (plain http is allowed to this machine, for development).
