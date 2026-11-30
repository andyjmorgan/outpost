# Outpost

Drive coding sessions on your own machines from a browser, with content
end-to-end encrypted between the browser and the machine.

Status: early, and running. Add a machine with one command, sign in, and start and steer Claude
Code sessions on it from a browser, through a relay that only sees ciphertext.

## Layout

- `cmd/outpost`: the server. Machines dial out to it, browsers connect to it, it relays between them.
- `cmd/outpost-host`: the host agent. Runs as you, dials out, serves sessions to your browsers.
- `cmd/outpost-mcp`: the MCP service, for claude.ai. A browser grants it a time-boxed key: see [docs/mcp.md](docs/mcp.md).
- `internal/securechannel`: the Noise layer and its record format.
- `internal/host`: the agent's packages. `peer` holds the host key and the browser keys it trusts.
- `internal/server`: the relay, sign-in, enrolment and the installer. It holds no content keys.
- `internal/client`: reference client in Go, the same contract the browser speaks.
- `web`: the browser client (React). `web/src/outpost` is the encrypted transport.
- `wire/host.openrpc.json`: the application wire contract.

## How trust works

There is no pairing step. Two sign-ins do everything.

1. A machine runs `outpost-host enrol` and signs in (device flow). It now knows which account
   owns it, and the server will route to it for that account.
2. A browser signs in. The request carries a fingerprint of the browser's own key as the
   OpenID Connect nonce, so the identity token that comes back says "this account, on this key".
3. The first time that browser opens a machine, it shows the machine that token inside a Noise
   handshake. The machine checks the issuer's signature itself, that the token is for its
   owner, and that it was issued for exactly the key in the handshake. Then it remembers the key.
4. Later connections are a mutual-key handshake with no token.

The server relays all of this and cannot produce a token, so it cannot add a browser to a
machine. It can see who talks to which machine, sizes and timing.

A trusted browser can also grant a service (the MCP service) a key of its own, for a while and
for viewing or steering only. That service sees what it reads: see [docs/mcp.md](docs/mcp.md).

What is taken on trust: the identity provider (whoever can sign in as you reaches your
machines), and the server for a machine's key on first contact (the browser pins it and refuses
a different one later). The page's own JavaScript is trusted too: whoever serves the web client
can change it.

## Run it locally

    go build -o bin/outpost ./cmd/outpost && go build -o bin/outpost-host ./cmd/outpost-host
    (cd web && npm install && npm run build)
    bin/outpost --dev --addr 127.0.0.1:8080 --web web/dist
    bin/outpost-host run --insecure-no-auth --hub ws://127.0.0.1:8080/api/v1/hosts/connect

Then open http://127.0.0.1:8080. `outpost-host browsers` lists the browsers a machine trusts.

## Releases

Every push to `main` that passes CI publishes a GitHub Release, and installed agents update
themselves: see [docs/releases.md](docs/releases.md).

## Origin

`internal/host`, `cmd/outpost-host` and `wire` were copied from
`andyjmorgan/DonkeyWork-Sandbox` at `5db4ed95` (`src/Fabric.Host`) and renamed.
Outpost uses its own config directory (`~/.config/outpost-host`), keychain
service, service unit and environment variables (`OUTPOST_*`), so it can run
beside `fabric-host` on one machine. It never adopts another product's state.

## Test

    go test ./...
    node web/tests/e2e.mjs            # browsers against the real server and agent, fake claude
