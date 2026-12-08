# Deploying the web client on its own

The web client ships in its own image, `outpost/web`, served by `outpost-web`, apart from the
server image `outpost/server`. A change to the client rolls out across two or more web pods
without touching the server, whose pods hold every machine's and browser's socket. A server
roll drains each pod in turn and moves its machines to another (see
[Running more than one relay](relay-ha.md)), but it is still a bigger event than a
client change, which moves no socket at all.

The server does not serve the client: it has no `--web` flag, and any path that is not one of
its own is a plain `404`. The server image carries no client and building it runs no npm.

## What goes where

One public host (`dash.agentoutpost.app`, and the `outpost.andrewmorgan.ai` alias), split by
path at the Cloudflare tunnel:

| Path | Served by |
| --- | --- |
| `/api/…`, including the sockets `/api/v1/hosts/connect` and `/api/v2/clients/connect`, the token exchange, the GitHub callback and `/api/v1/agent/latest` | server |
| `/install.sh`, `/download/…` | server (the signed agent binaries of its release) |
| everything else: `/`, the client's routes (`/grant`, `/preferences`, …), `/assets/…`, `/brand/…` | web |

The browser still sees one origin, so nothing that depends on it changes: the CSP's
`connect-src 'self'`, sign-in's redirect URIs (`location.origin + …`, already registered in
Keycloak), the token endpoint, the socket URLs, the install command the Machines page shows,
and the GitHub callback's redirect to `/preferences`.

The web pods never carry a socket: the tunnel sends those straight to the server, so rolling
the web pods drops nothing.

The same routing is in two more places, so local development and the browser tests see what
production does: `web/vite.config.ts` (the dev server's proxy) and `web/tests/front.mjs` (the
front the browser tests run). A new server path outside `/api/` has to be added to all three,
and to the tunnel; keeping server routes under `/api/` avoids that.

`outpost-web` serves the client with `internal/webapp`: the CSP (with the inline theme script's hash), `Referrer-Policy`, `X-Frame-Options` and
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
clashes with a new one. An image with no lists (as server images up to `06fca64` were, with
the client in `/web`) is read as one build.

One window remains. During a rollout, a page loaded from a new pod can ask an old pod for an
asset only the new build has. That is a `404`, and if it is the entry script, a blank page until
reload. It lasts while old and new pods overlap (a few seconds with the settings below). The
`404` is not cached, so a reload always works.

## Build and push

Production images are built automatically. When CI passes on a push to `main`, the office
cluster's builder (`clusters/office/applications/outpost-build` in the lab repo) builds
`Dockerfile.web` with BuildKit straight from the commit on GitHub and pushes
`192.168.0.140:5555/outpost/web:<short sha>` (and `:v0.1.N` for a release commit). Its build
args:

```
VERSION=v0.1.<commits on main>
PREVIOUS=<see below>
```

The digests are in ConfigMap `outpost-images` in namespace `outpost-build`, along with the
carry line each build printed:

```sh
kubectl --context=office -n outpost-build get cm outpost-images -o jsonpath='{.data.latest\.md}'
```

`PREVIOUS` must carry the build browsers actually loaded. The builder reads the image
`outpost-web` runs now. If that image is one of the builder's last nine builds, `PREVIOUS` is
the builder's newest web image, which chains back through the live one; otherwise it is the
live image itself. Either way every image built since the last roll carries the live build, so
any of them can be rolled. Leaving `PREVIOUS` out carries nothing. That is fine for
development, but in production every open tab gets the reload prompt the first time it
lazy-loads a chunk.

`Dockerfile.web` copies only `/web` and `/web-builds` from `PREVIOUS`, by name, and gives every
`PREVIOUS` a `/web-builds` first so a server image works too. Keep it that way: copying `/`
from another stage breaks kaniko (`read /proc/1/clear_refs: invalid argument`), which CI and
earlier production builds use. `VERSION` only names the build in `/web-builds`, so it need not
be a published release.

By hand, only as a fallback, Docker builds the same image. The tag is the commit.

```sh
sha=$(git rev-parse --short HEAD)
reg=192.168.0.140:5555/outpost
# The web image now running.
running=$(kubectl --context=office -n outpost get deploy outpost-web \
  -o jsonpath='{.spec.template.spec.containers[0].image}')

docker build -f Dockerfile.web \
  --build-arg VERSION=v0.1.$(git rev-list --count HEAD) \
  --build-arg PREVIOUS="$running" \
  -t "$reg/web:$sha" .
docker push "$reg/web:$sha"
```

When a change needs both images, roll the server out first and the client second. A new
client may call an API the old server does not have; an old client keeps working against a
new server.

## Rollback

- A bad web image: `kubectl -n outpost rollout undo deploy/outpost-web`, or put the previous
  tag back. Tabs on the newer build that need a chunk the older image lacks get the reload
  prompt.
- A bad server image: redeploy the previous server image. It rolls one pod at a time with the
  usual drain, as every server deploy does.
- Undoing the split: the server no longer carries the client, so pointing the tunnel back at it
  alone is not enough. Redeploy a server image from before the client was taken out (any
  `outpost/server` up to `06fca64`, which serve the client from `/web`), then restore the
  tunnel's single rule per host and restart cloudflared.

## Running it locally

Run `outpost --dev` and, in `web/`, `npm run dev`. Vite serves the client and proxies the
server's paths to `127.0.0.1:8080`, as the tunnel does; `npm run build && npx vite preview`
does the same with a production build. The README has the steps.

To try `outpost-web` itself:

```sh
(cd web && npm run build)
go run ./cmd/outpost-web --addr 127.0.0.1:8081 --web web/dist
```

On its own it serves the client only; the API is on the server.
