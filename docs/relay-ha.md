# Running more than one relay

The relay runs as several identical processes behind one address. A machine's socket is at one
of them; a client may arrive at any. This page says what changed on the wire for the web app,
the iOS app and the agent, and what a deployment needs.

## How it works

- PostgreSQL holds which process has each machine: `devices.owner_pod` and a connection number,
  `devices.conn_gen`, that goes up each time the machine connects. The newest connection wins.
- A process that loses a machine closes the older socket. It hears through `NOTIFY`, and checks
  the table itself every 15 seconds in case it missed one.
- A client that arrives at a process which does not hold its machine is carried to the one that
  does over a gRPC connection between the two. Machine-to-machine channels cross the same way.
  The frames are not read or changed on the way.
- Tickets, the directory, preferences, "has this account an app open" and each client's
  presence lease ([contract.md](contract.md#presence-leases)) are all in PostgreSQL, so every
  process gives the same answer.
- An alert waiting to be seen in an app ([contract.md](contract.md#alerts-seen-in-an-app)) is
  held in memory by the process that holds the machine's socket. Word that it was seen may
  arrive at any process, which passes it on through `NOTIFY`. If that is lost, the phone is
  alerted after the 10 seconds. A process told to stop sends what it holds before it goes;
  one that crashes loses it.
- An alert that was seen and waits for its answer is in PostgreSQL (`relay_kept_alerts`,
  unlogged). Every process checks it every 5 seconds, and whichever takes a due alert deletes
  it in the same statement, so the phone is alerted once. Word that the request was answered
  (`cleared`) is applied by the process holding the machine's socket.
- A machine that says nothing for 75 seconds is taken for dead (the agent pings every 15).

## What clients see

Nothing changes in the HTTP API. `GET /api/v1/hosts` returns the same fields, and `online` is
true whichever process holds the machine. A ticket from one process is good at any other, once.
A client reaches its machines on one socket with a channel per machine; that socket, and what it
does during a restart (`relay.relocate`), is in [relay-mux.md](relay-mux.md).

### One new close reason: `relay_moved`

The last frame on a client channel is `[kind = 4 close][reason]`. There is one new reason.

| Reason | Meaning | What the client does |
|---|---|---|
| `relay_moved` | This path is closing. The machine is still online. | Dial the machine again at once and handshake again: on the same socket, or on a new one if the process the socket is at is stopping ([relay-mux.md](relay-mux.md#a-channels-life)). Show nothing. |
| `host_gone` | The machine's socket has gone. Unchanged. | As today: mark it offline, retry with backoff. |

`relay_moved` is sent in two cases:

1. The machine moved to another process (its agent reconnected, or was asked to move for a
   restart). The new dial reaches it at its new home.
2. The process the client's socket is at is restarting, and the client did not move its socket
   in time. Each of its channels is told `relay_moved`, and then the socket is closed with 4411.

A client should treat it as a reconnect it does not mention: no toast, no offline mark, no
spinner unless the new connection takes longer than about a second. A request that was in
flight when the channel closed has an unknown outcome, exactly as with any other close: read
state again after reconnecting rather than sending the request again blindly.

A client that does not know `relay_moved` still works. It takes it for an unknown close and
reconnects with its usual backoff and its usual notice.

### HTTP 503 while a process restarts

For a few seconds a restarting process may still be sent a new connection. It answers the
WebSocket upgrade, for clients and machines alike, with `503`. Try again at once, then with
the usual backoff: the next attempt lands on another process.

### Order of events in a planned restart

```mermaid
sequenceDiagram
    participant C as Client
    participant A as Process A (restarting)
    participant B as Process B
    participant M as Machine's agent
    Note over A: stops being sent new connections
    A->>C: relay.relocate {withinSeconds: 30}
    A->>M: host.relocate {withinSeconds: 30}
    C->>B: new ticket, second socket
    M->>B: second socket, proves its key
    Note over B: B now holds the machine
    A->>C: close relay_moved (the channel on the first socket)
    A->>M: closes the first socket (4410)
    C->>B: dial and handshake on the second socket, then closes the first
    Note over C,M: sessions carry on, the machine was never offline
```

The gap a client sees is its own reconnect: one ticket request and one handshake per machine.

## What the agent sees

### `host.relocate`

A notification from the relay on the control plane:

```json
{"jsonrpc": "2.0", "method": "host.relocate", "params": {"withinSeconds": 30}}
```

The agent opens a second socket to the same address, proves its key on it, and only then lets
go of the first. Channels on the first socket end with `relay_moved`; the agent does not report
a disconnect and does not back off. If the second socket cannot be opened it keeps the first
until the relay closes it. An agent from before this message ignores it and is closed with
4411 when the time is up, then reconnects as from any other drop.

### Close codes on the machine socket

| Code | Meaning | Agent |
|---|---|---|
| 4401 | Not authorised. Unchanged. | Refresh the token, retry. |
| 4403 | The machine was removed. Unchanged. | Stop for good. |
| 4409 | Replaced. No longer sent. | (Stopped for good.) |
| 4410 | A newer connection of this machine took over. New. | Retry. |
| 4411 | This process is restarting. New. | Retry. |
| 1013 | The machine's key is held by a live connection that proved it, or storage is briefly unavailable. | Retry. |

4409 used to tell an agent to stop. With several processes a second connection is the normal
way a machine moves, so it can no longer be read as "someone else has your identity". Two
copies of one enrolment that share a key now take the machine from each other in turn instead
of one stopping; a copy with a different key is still refused (1013).

## Deploying it

| Setting | Flag | Environment | Default |
|---|---|---|---|
| Where the mesh listens | `--mesh-listen` | `OUTPOST_MESH_LISTEN` | off |
| The address other processes dial | `--mesh-advertise` | `OUTPOST_MESH_ADVERTISE` | none |
| Wait after failing readiness | `--drain-settle` | `OUTPOST_DRAIN_SETTLE` | 5s |
| Time machines and clients get to move | `--drain-grace` | `OUTPOST_DRAIN_GRACE` | 30s |

- Advertise the pod's own IP: `OUTPOST_MESH_ADVERTISE=$(POD_IP):9443` with `POD_IP` from the
  downward API. Not the service name.
- The mesh port is plain gRPC with a per-process token read from PostgreSQL. Keep it inside the
  cluster: a network policy that lets only relay pods reach it.
- `terminationGracePeriodSeconds` must be longer than settle plus grace: 45 or more with the
  defaults. On SIGTERM the process fails `/readyz`, waits the settle time, asks its machines to
  move, and exits when it is empty or the grace has passed.
- `/readyz` must be the readiness probe, so a restarting process is taken out of the service.
- Roll one pod at a time (`maxUnavailable: 0`, `maxSurge: 1`), so there is always somewhere to
  move to.
- `OUTPOST_DATABASE_URL` must reach PostgreSQL directly, or through a pooler in session mode:
  `LISTEN` does not work through a transaction-mode pooler. Without it a process still catches
  up every 15 seconds, only more slowly.
- Every process needs the same feature settings (sibling access, MCP, push). They are read from
  the environment of each one.
- The schema changes are applied at start under an advisory lock, and are additive: an older
  process keeps working beside a newer one during the first roll. In that first roll the older
  process does not know about the newer ones, so expect ordinary reconnects once; every roll
  after it is the quiet kind.
- Every process needs the same `OUTPOST_DATA_KEY` (`openssl rand -base64 32`). It seals the
  GitHub tokens kept in PostgreSQL (AES-256-GCM, `internal/server/sealer.go`), and the server
  will not start without it. A process seals any plain tokens it finds when it starts. During the
  first roll onto sealing, an older process reads sealed tokens as gibberish, so GitHub listings
  can fail there until it is replaced, and a token it writes stays plain until the next start.
  Losing the key loses the tokens: people connect GitHub again.
- The MCP service is separate and already runs as several copies; they need the same
  `OUTPOST_MCP_SECRET`.

## What is not covered

- A PostgreSQL outage: no new connections, and no takeovers, until it is back. Channels that
  are already open keep going.
- A process that crashes: its machines and clients reconnect with their usual backoff, and the
  machines are listed offline for up to 20 seconds first.
- A machine-to-machine channel open during a restart ends with `host_gone`; the caller dials
  again.
