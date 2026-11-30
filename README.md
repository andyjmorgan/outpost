# Outpost

Drive coding sessions on your own machines from a browser, with content
end-to-end encrypted between the browser and the machine.

Status: early. The host agent is extracted from Fabric and runs; the
encrypted channel, server and web client are being built on top of it.

## Layout

- `cmd/outpost-host`: the host agent. Runs as you, dials out, serves sessions.
- `internal/host`: the agent's packages (processes, Claude, Codex, files, git, terminals).
- `wire/host.openrpc.json`: the application wire contract.

## Origin

`internal/host`, `cmd/outpost-host` and `wire` were copied from
`andyjmorgan/DonkeyWork-Sandbox` at `5db4ed95` (`src/Fabric.Host`) and renamed.
Outpost uses its own config directory (`~/.config/outpost-host`), keychain
service, service unit and environment variables (`OUTPOST_*`), so it can run
beside `fabric-host` on one machine. It never adopts another product's state.

## Test

    go test ./...
