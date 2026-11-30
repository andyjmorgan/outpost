# Outpost

Drive coding sessions on your own machines from a browser, with content
end-to-end encrypted between the browser and the machine.

Status: early. A browser can pair with a machine, start a Claude Code session on it, prompt
it and approve tool calls, all through a relay that only sees ciphertext. Sign-in is not built
yet, so the server only runs in `--dev` mode on a loopback address.

## Layout

- `cmd/outpost`: the server. Hosts dial out to it, browsers connect to it, it relays between them.
- `cmd/outpost-host`: the host agent. Runs as you, dials out, serves sessions to paired browsers.
- `internal/securechannel`: the Noise layer (IK to pair, KK once paired) and its record format.
- `internal/host`: the agent's packages. `peer` holds the host key, approved keys and scopes.
- `internal/server`: the relay. It holds no keys and has no method it can run on a host.
- `internal/client`: reference client in Go, the same contract the browser speaks.
- `web`: the browser client (React). `web/src/outpost` is the encrypted transport.
- `wire/host.openrpc.json`: the application wire contract.

## Run it locally

    go build -o bin/outpost ./cmd/outpost && go build -o bin/outpost-host ./cmd/outpost-host
    (cd web && npm install && npm run build)
    bin/outpost --dev --addr 127.0.0.1:8080 --web web/dist
    bin/outpost-host run --insecure-no-auth --hub ws://127.0.0.1:8080/api/v1/hosts/connect
    bin/outpost-host pair --web http://127.0.0.1:8080     # open the link it prints

`outpost-host peers` lists paired browsers; `peers revoke <id>` removes one.

## Trust model in one paragraph

A pairing link carries the host's public key and a single-use token in its URL fragment, which
browsers never send to a server. The browser pins that key and proves the token to the host
inside a Noise handshake; the host then stores the browser's key with a set of scopes. Every
later connection is a mutual-key handshake. The server routes frames and can see who talks to
which machine, sizes and timing. It cannot read content, forge it, or run anything on a host.
The page's own JavaScript is still trusted: whoever serves the web client can change it.

## Origin

`internal/host`, `cmd/outpost-host` and `wire` were copied from
`andyjmorgan/DonkeyWork-Sandbox` at `5db4ed95` (`src/Fabric.Host`) and renamed.
Outpost uses its own config directory (`~/.config/outpost-host`), keychain
service, service unit and environment variables (`OUTPOST_*`), so it can run
beside `fabric-host` on one machine. It never adopts another product's state.

## Test

    go test ./...
    node web/tests/e2e.mjs            # browsers against the real server and agent, fake claude
