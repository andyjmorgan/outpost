# Deploying the web client on its own

The web client can ship in its own image, `outpost/web`, served by `outpost-web`, apart from the
server image `outpost/server`. A change to the client then rolls out across two or more web
pods without restarting the server, which runs as one pod (`Recreate`) and holds every
machine's and browser's socket in memory.

The server image still serves the client too (`OUTPOST_WEB=/web`), so nothing changes until the
tunnel routes by path, and routing everything back to the server undoes it.

## What goes where

One public host (`dash.agentoutpost.app`, and the `outpost.andrewmorgan.ai` alias), split by
path at the Cloudflare tunnel:

| Path | Served by |
| --- | --- |
| `/api/…`, including the sockets `/api/v1/hosts/connect` and `/api/v1/clients/connect`, the token exchange, the GitHub callback and `/api/v1/agent/latest` | server |
| `/install.sh`, `/download/…` | server (the signed agent binaries of its release) |
| everything else: `/`, the client's routes (`/grant`, `/preferences`, …), `/assets/…`, `/brand/…` | web |

The browser still sees one origin, so nothing that depends on it changes: the CSP's
`connect-src 'self'`, sign-in's redirect URIs (`location.origin + …`, already registered in
Keycloak), the token endpoint, the socket URLs, the install command the Machines page shows,
and the GitHub callback's redirect to `/preferences`.

The web pods never carry a socket: the tunnel sends those straight to the server, so rolling
the web pods drops nothing.

`outpost-web` serves the client with the same handler as `outpost --web` (`internal/webapp`):
the same CSP (with the inline theme script's hash), `Referrer-Policy`, `X-Frame-Options` and
`nosniff`, `index.html` for the client's routes with `no-cache`, `/assets/` as immutable for a
year. A miss under `/assets/` is a `404` with `no-store`, so the edge never keeps it. It answers
`404` for the server's paths (`/api/`, `/install.sh`, `/download/`) rather than `index.html`,
so a routing mistake is obvious. Its own probes are `/livez` and `/readyz`.

The server's `/healthz` and `/readyz` are for the cluster only: the kubelet probes the pod
directly, and the tunnel does not route them to the server. Publicly they reach the web pods,
where `/healthz` is a `404`.

## Old assets stay available

A tab keeps running the build it loaded and fetches its code-split chunks (Mermaid,
highlighting, the terminal) by hashed name when it first needs them. When a chunk is gone the
import fails and the tab offers a reload (`web/src/staleBuild.ts`). That check needs no
version endpoint: the failed import is the signal.

So that it rarely comes to that, each web image carries the hashed assets of the builds before
it. `Dockerfile.web` takes the image it replaces as `PREVIOUS`, copies the assets its last
`KEEP_BUILDS` builds used (default 10, this one included) and records this build's list in
`/web-builds`, which is not served. Names carry their content hash, so a carried file never
clashes with a new one. For the first web image, `PREVIOUS` is the server image running now:
its one build is carried the same way.

One window remains. During a rollout, a page loaded from a new pod can ask an old pod for an
asset only the new build has. That is a `404`, and if it is the entry script, a blank page until
reload. It lasts while old and new pods overlap (a few seconds with the settings below). The
`404` is not cached, so a reload always works.

## Build and push

From the workstation, as with the server image (`docs/releases.md`). The tag is the commit.

```sh
sha=$(git rev-parse --short HEAD)
reg=192.168.0.140:5555/outpost
# The web image now running (the server image's tag for the first one).
running=$(kubectl --context=office -n outpost get deploy outpost-web \
  -o jsonpath='{.spec.template.spec.containers[0].image}')

docker build -f Dockerfile.web \
  --build-arg VERSION=v0.1.$(git rev-list --count HEAD) \
  --build-arg PREVIOUS="$running" \
  -t "$reg/web:$sha" .
docker push "$reg/web:$sha"
```

Build from the image that is actually running, not one that was never deployed, so the chain
of carried builds follows what browsers actually loaded. Leaving `PREVIOUS` out carries
nothing. That is fine for development, but in production every open tab gets the reload
prompt the first time it lazy-loads a chunk.

The server image is built as before. Until it stops shipping the client, it still contains one,
which goes unused once the tunnel splits.

When a change needs both images, roll the server out first and the client second. A new
client may call an API the old server does not have; an old client keeps working against a
new server.

## Running it locally

Nothing changes for development: `outpost --dev --web web/dist`, or `npm run dev` in `web/`,
which proxies `/api` and the sockets to a local server. To try `outpost-web` itself:

```sh
(cd web && npm run build)
go run ./cmd/outpost-web --addr 127.0.0.1:8081 --web web/dist
```

On its own it serves the client only; the API is on the server.
