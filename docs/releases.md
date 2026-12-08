# Releases and agent updates

## How a version is made

Every pull request and push to `main` runs `.github/workflows/ci.yml`, which first works out
what the change touched and runs only the checks for that:

| The change touches | Runs |
| --- | --- |
| Go code, `go.mod`, the wire contract | gofmt, `go vet`, `go test ./...`; the agent's build (amd64 and arm64), `go vet` and `go test ./internal/host/...` on Windows; the web build and the browser tests in Chromium |
| the web client (`web/`) | the web typecheck, build and unit tests; the browser tests |
| what goes into the server image (Go code other than `outpost-web`'s, `Dockerfile`) | a build of the server image, which is then run and checked |
| what goes into the web image (`web/`, `outpost-web`, `Dockerfile.web`) | a build of the web image, which is then run and checked |
| `.github/workflows/ci.yml` | everything |

A push to `main` that changes the server or the agents, once its checks pass, publishes a
GitHub Release from the same run. Nobody tags anything. A change to the web client alone makes
no release: it ships in its own image (see [Deploying the web client on its own](web-deploy.md)),
and a release would only move every machine to identical agent binaries under a new number.

The version is `v0.1.<commits on main>`: `v0.1.$(git rev-list --count HEAD)` gives the same
answer on any checkout. It only ever grows, and a run that finishes after a newer release exists
publishes nothing. Versions skip the numbers of commits that made no release. To start a new line
(`v0.2.x`), change `VERSION_BASE` in the workflow.

A release carries:

- `outpost-host-{linux,darwin}-{amd64,arm64}`: the agent
- `outpost-host-windows-{amd64,arm64}.exe`: the agent for Windows
- `outpost-linux-amd64`: the server
- `SHA256SUMS`: a SHA-256 of each of the above
- `SHA256SUMS.sig`: the release key's signature over `SHA256SUMS` and the version (see below)

Both images are built for you. When CI passes on a push to `main`, a builder in the office
cluster (`clusters/office/applications/outpost-build` in the lab repo) builds the server and
web images from that commit within a few minutes and pushes them to Nexus as
`outpost/server:<short sha>` and `outpost/web:<short sha>`, plus `v0.1.N` when the commit is
release `v0.1.N`. It records each commit's digests in ConfigMap `outpost-images`:

```sh
kubectl --context=office -n outpost-build get cm outpost-images -o jsonpath='{.data.latest\.md}'
```

So rolling is a lookup and a digest bump in the deployment manifests; nobody builds. A commit
whose CI failed gets no images. The builder pulls from GitHub, rather than CI pushing to the
lab, because this repo is public and a self-hosted runner could be reached by fork pull
requests.

The server image is built from the `Dockerfile` with `--build-arg VERSION=v0.1.N`, after CI has
published that release. The builder uses the newest published, signed release at or before the
commit. By hand, use the latest release (`gh release view --json tagName --jq .tagName`):
when the newest commits on `main` changed only the web client, `v0.1.$(git rev-list --count
HEAD)` names a release that was never made. The build compiles the server and stamps it with the version. It does
not compile agents: it downloads `SHA256SUMS` and `SHA256SUMS.sig` from GitHub and checks the
signature, then downloads the release's four Linux and macOS `outpost-host-*` binaries and the
two Windows ones when `SHA256SUMS` lists them (releases from before Windows have none), checks
their checksums, and puts them in `/downloads` with a `VERSION` file. The build fails if the release doesn't exist (yet), or isn't
signed. The server serves those files under `/download/`, so an agent following the server gets
exactly the bytes CI built and signed.

    docker build --build-arg VERSION=v0.1.N .   # by hand, only as a fallback

That baked-in release is now only the fallback. Once a target version is set, the server offers
that release instead, fetched from Cloudflare R2, with no new image and no restart. See
[Shipping an agent](#shipping-an-agent).

The image carries no web client. The client ships in its own image, `outpost/web`, from
`Dockerfile.web`, deployed apart from the server so a client change doesn't restart the
server's pod. See [Deploying the web client on its own](web-deploy.md).

## Signed releases

The release job signs each release with an Ed25519 key. The signature covers this message, so a
`SHA256SUMS` signed for one version can't be offered as another:

    outpost-release v1\n<version>\n<the exact bytes of SHA256SUMS>

`SHA256SUMS.sig` is four lines of text: `outpost-release v1`, `version <version>`,
`key <base64 public key>` and `signature <base64 signature>`. The key line only names the key;
the agent checks the signature against the keys built into it, never the one in the file.

`internal/tools/releasesign` makes and checks signatures. It isn't shipped. CI runs it after
`SHA256SUMS`, then checks the new signature against the keys built into the agent before it
publishes. A missing or wrong secret fails the release job instead of every machine's next
update.

### Where the keys live

The agent trusts three public keys, in `internal/host/update/sign.go`. The README lists their
fingerprints, and `outpost-host status` prints them on its `release keys:` line.

| Key | Purpose | Seed |
| --- | --- | --- |
| `current` | signs every release | GitHub Actions secret `OUTPOST_RELEASE_SIGNING_KEY`, and offline |
| `next` | the planned rotation | offline only |
| `recovery` | for when `current` and `next` are both lost or leaked | offline only |

The secret holds the base64 of the key's 32-byte Ed25519 seed. All three seeds are kept offline
in the owner's Bifrost as `outpost-release-signing-current`, `outpost-release-signing-next` and
`outpost-release-signing-recovery`. Only `current` is in GitHub.

### Rotating the signing key

Rotate on a schedule, or straight away if the `current` seed may have leaked.

1. Make a fresh key pair. Store its seed in Bifrost as the new `outpost-release-signing-next`,
   after moving the old `next` seed to `outpost-release-signing-current`.
2. In one pull request, change the built-in set in `internal/host/update/sign.go`: the old `next`
   becomes `current`, the fresh key becomes `next`, `recovery` stays and the retired key goes.
   Update the README table and the expected keys in `sign_test.go`.
3. Set `OUTPOST_RELEASE_SIGNING_KEY` to the old `next` seed, then merge.

Releases from then on are signed with the old `next` key. Machines still on earlier builds
already trust it, so they take the new release, and from then on they no longer accept the
retired key.

Use `recovery` only when `current` and `next` are both compromised or lost. Sign with it the same
way, in a release whose built-in set replaces both lost keys with fresh ones. Then make a new
recovery key in the next rotation.

### Moving from unsigned releases

Agents built before signing (every release before the first signed one) don't check
signatures. They take one last update the old way, trusting the server's checksum, to the first
build that verifies. From then on every update must be signed. The first signed release needs
a server image built from it before machines move to it.

## Shipping an agent

A new agent ships without rebuilding or restarting the server. The servers keep the release they
offer in the database, and every server process reads it on each request, so a change reaches
all of them at once.

1. Merge the change. CI publishes the release `v0.1.N` to GitHub Releases and uploads its six
   agents, `SHA256SUMS` and `SHA256SUMS.sig` to R2 under `v0.1.N/` (the "Upload the agents to R2"
   step of the release job). A server fetching a release from R2 takes the two Windows agents
   when its `SHA256SUMS` lists them, so a release from before Windows can still be a target or
   a pin.
2. Try it on one machine first. In a server pod:

       kubectl exec deploy/outpost -- /outpost agent-release pin easternkingdoms v0.1.N

   The machine is named by its device id or its name. `pin` fetches the release from R2 and
   checks its signature and checksums first, and refuses a release that fails.
3. Wait for the machine to update (within four hours, or run `outpost-host update` on it), and
   check it connects and works.
4. Offer it to every machine, and drop the pin:

       kubectl exec deploy/outpost -- /outpost agent-release set v0.1.N
       kubectl exec deploy/outpost -- /outpost agent-release unpin easternkingdoms

`/outpost agent-release` on its own shows the target and the pins. `clear` removes the target, so
the servers go back to the release in their image. A server ships an older agent only to new
installs: installed agents never move to an older or equal version, so a rollback means
publishing a fixed release (or `outpost-host update --rollback` on the machine).

The command needs `OUTPOST_DATABASE_URL` and `OUTPOST_AGENT_RELEASES_URL`, which the server pod
already has. `--no-check` skips the fetch and check (for example while R2 is down), and the
servers still refuse to serve a release that doesn't verify.

### What the server serves

On each request for `/api/v1/agent/latest` or `/download/…` the server picks:

1. the machine's pin, when the request comes from an enrolled machine with its own token,
2. else the target version,
3. else, when the target can't be served yet, the last target this process served,
4. else the release in its image (`/downloads`, `OUTPOST_DOWNLOADS`),
5. else its own version, from R2.

A release is fetched from `OUTPOST_AGENT_RELEASES_URL/<version>/` the first time it's needed
(each server also looks for a new target or pin every 15 seconds and fetches it ahead of time).
The server checks `SHA256SUMS.sig` against the same built-in keys as the agent, for exactly that
version, and each binary against the signed `SHA256SUMS`, before it serves anything. Verified
releases are kept in `OUTPOST_AGENT_CACHE` (by default `/tmp/outpost-agent-releases`, about
100 MB a release). A cached release is checked again when a process starts using it, and a
release nothing offers any more is deleted. When R2 can't be reached the server keeps serving
what it served, logs `agent releases: fetching v0.1.N: …`, and tries again after 30 seconds.
Enrolment and `install.sh` never depend on R2.

When the target changes between an agent's check and its download, the agent finds that the
signature names another version and refuses it. It installs the new target on its next check.

### Setting up Cloudflare R2 (once)

1. In the Cloudflare dashboard, open **R2 Object Storage** and turn R2 on for the account.
2. Create a bucket called `outpost-releases` (location automatic, Standard storage).
3. Make it publicly readable: in the bucket's **Settings**, under **Public access**, either
   connect a custom domain (for example `releases.agentoutpost.app`) or allow the
   `r2.dev` subdomain. Note the public URL, for example
   `https://pub-<hash>.r2.dev`. Only reading is public; the servers check everything they fetch.
4. Under **R2 Object Storage → Manage API tokens**, create an API token:
   - permission **Object Read & Write**,
   - **Apply to specific buckets only**: `outpost-releases`,
   - no expiry, or a long one with a reminder to rotate it.

   Copy the **Access Key ID** and **Secret Access Key** it shows (only once), and the account ID
   (on the R2 overview page, or in the S3 endpoint `https://<account-id>.r2.cloudflarestorage.com`).
5. In GitHub, under the repository's **Settings → Secrets and variables → Actions**, add:

   | Kind | Name | Value |
   | --- | --- | --- |
   | Variable | `R2_ACCOUNT_ID` | the Cloudflare account ID |
   | Variable | `R2_BUCKET` | `outpost-releases` |
   | Variable | `OUTPOST_AGENT_RELEASES_URL` | the public URL from step 3 (optional: CI reads the upload back and verifies it) |
   | Secret | `R2_ACCESS_KEY_ID` | the token's Access Key ID |
   | Secret | `R2_SECRET_ACCESS_KEY` | the token's Secret Access Key |

   Until these exist the upload step is skipped with a notice, and releases go to GitHub only.
   The desktop workflow uses the same settings to put desktop releases under `desktop/` in the
   same bucket, and needs the public URL for its catalog
   ([desktop.md](desktop.md#the-catalog-in-r2)). The public site reads `desktop/latest.json`
   from the browser, which needs the bucket's CORS rule given there.
6. Give the server deployment `OUTPOST_AGENT_RELEASES_URL=<the public URL>`. If its root
   filesystem is read-only, mount an `emptyDir` at `/tmp` (1 GiB is plenty): the cache lives
   there, and `outpost agent-release set` and `pin` check a release in a scratch directory there.

The first release published after step 5 is the first in R2. To put an earlier one there too:

    gh release download v0.1.N --repo andyjmorgan/outpost --dir v0.1.N \
      -p 'outpost-host-*' -p SHA256SUMS -p SHA256SUMS.sig
    for f in v0.1.N/*; do
      aws s3 cp "$f" "s3://outpost-releases/$f" --endpoint-url https://<account-id>.r2.cloudflarestorage.com
    done

## How the agent updates

A release build of `outpost-host` checks for something newer about 45 seconds after it starts
and then every four hours, give or take 20%. When there is, it

1. downloads `SHA256SUMS` and `SHA256SUMS.sig`, and refuses the release unless the signature
   is from a built-in key for exactly the version offered,
2. waits until no session is waiting on you or in the middle of a turn (see below),
3. downloads the binary for its platform to a temporary file beside itself,
4. checks its SHA-256 against the signed `SHA256SUMS`, and that it starts and reports the
   expected version,
5. keeps the running binary as `outpost-host.prev` and renames the new one over it (on Windows,
   which won't rename over a running program, `outpost-host.prev.exe`; the running one is first
   renamed aside, and removed once nothing runs it),
6. checks again that nothing is waiting on you or running (something may have started during
   the download), and restarts into the new binary, in place, under the same service. Windows
   can't replace a running process, so there the agent starts the new binary under the same
   scheduled task and exits; the new one waits for the old one to be gone.

A session waiting on you (an approval, a question, a plan to review, a form to fill in) holds
the restart back for as long as it waits. The decision is yours, and the agent that asked goes
with the process: after a restart only a question can still be answered (as a message); an
approval, plan or form is marked as interrupted. A running turn holds the restart back for up
to 12 hours; after that the update goes ahead, and the turn is picked up again after the restart
where the agent can resume it. While an update waits, the `updates:` line of `outpost-host
status` starts with what it is waiting for, for example
`waiting — 2 sessions need you (v0.1.250 goes in after)`.

Sessions carry on after the restart. It never installs an older or equal version, and a
development build (version `dev`, or a commit hash) never updates itself. A refused release is
logged, and the `updates:` line of `outpost-host status` says why (for example
`refusing v0.1.250: release signature: SHA256SUMS.sig is missing`).

    outpost-host update --check     # is there something newer?
    outpost-host update             # install it now and restart the service
    outpost-host update --force     # ... even while a session waits on you
    outpost-host update --rollback  # put back the binary the last update replaced
    outpost-host status             # the "updates:" line says what happened last

`outpost-host update` (and `--rollback`) warns when a turn is running, and refuses to restart
while a session waits on you unless you add `--force`. `--no-restart` needs neither.

### Rollback

A new version is on probation until it connects to the control plane. The previous binary is
put back, without the network, when the new one

- starts more than three times without connecting (it keeps crashing, and systemd or launchd
  restarts it every 10 seconds), or
- hasn't connected within five minutes of starting.

The probation record and the reason for a rollback are in `update.json` in the state directory,
and on the `updates:` line of `outpost-host status`. Automatic updates then skip the version that
was taken out until a newer one is published; `outpost-host update` installs it again if you
ask. A version on probation isn't replaced by a newer one until it has connected, so
`outpost-host.prev` is always a version that worked. `outpost-host update --rollback` puts it
back by hand at any time.

A network outage during probation also counts as not connecting. The rollback is then harmless:
the previous version keeps running, and the next release updates it as usual.

### Where updates come from

By default the agent follows the server it is enrolled with: `GET /api/v1/agent/latest` on the
server names the version of the agent binaries it offers, and the agent downloads from
`/download/…` as the install script does, together with `/download/SHA256SUMS` and
`/download/SHA256SUMS.sig`. Which release that is, is a setting on the server (see
[Shipping an agent](#shipping-an-agent)). The agent sends its device id (`X-Device-Id`) and its
sign-in token with these requests, so a machine pinned to another release gets that one. An agent
without them, or the install script, gets the default.

The agent can read GitHub Releases directly instead:

    OUTPOST_UPDATE_SOURCE=github           # set before `outpost-host install`
    OUTPOST_UPDATE_REPO=owner/name         # default andyjmorgan/outpost

A private repository needs a token that can read it, in `~/.config/outpost-host/github-token`
(mode 0600) or `OUTPOST_UPDATE_GITHUB_TOKEN`. A public repository needs none.

Either way the signature decides. A server or repository can choose which signed release a
machine runs, but it can't make the agent install something the release key didn't sign. The
install script is the exception: it trusts the server it's fetched from. The README lists the
key fingerprints to check a first install against.

### Turning it off

    OUTPOST_UPDATE=off outpost-host install    # the service keeps the setting
    outpost-host run --no-update               # in the foreground

Updates are fetched over https only (plain http is allowed to this machine, for development).
