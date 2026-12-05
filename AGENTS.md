# Outpost: notes for agents

Read the [README](README.md) first, then the guide for what you're changing (links in its
"If you want to" table).

## Before you push

CI fails on any of these (see `.github/workflows/ci.yml`):

    gofmt -l cmd internal        # must print nothing
    go vet ./...
    go test ./...
    cd web && npm run build && npm test   # when web/ or wire/ changed

Changed `wire/host.openrpc.json`? Run `go generate ./internal/host/wire` and commit the result.
Postgres tests run only with `OUTPOST_TEST_DATABASE_URL` set to a scratch database.

## Releases and shipping the host agent

Every push to `main` that changes the server or the agent publishes a signed release
`v0.1.<commits on main>` to GitHub Releases and to the R2 bucket `outpost-releases`. Nobody tags
anything. See [docs/releases.md](docs/releases.md).

**A new host agent ships without rebuilding or restarting the server.** The version machines are
offered is a setting in the server's database, not the server image. In a server pod:

    /outpost agent-release show
    /outpost agent-release pin <machine id or name> v0.1.N   # canary one machine first
    /outpost agent-release set v0.1.N                        # then every machine
    /outpost agent-release unpin <machine>
    /outpost agent-release clear                             # back to the image's release

On the office cluster that is `kubectl --context=office -n outpost exec deploy/outpost --
/outpost agent-release …`. Don't build or roll a server image just to ship an agent, and
remember that rolling a server image for a server change doesn't change the target either.
`set` and `pin` refuse a release that isn't in R2 or doesn't verify. Machines never install
an older or equal version, so a bad agent is fixed by publishing a newer one. Details:
[Shipping an agent](docs/releases.md#shipping-an-agent).

The web client ships on its own image ([docs/web-deploy.md](docs/web-deploy.md)); a web-only
change makes no release.
