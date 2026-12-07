# One socket per client (API v2)

A client opens one WebSocket to the relay and reaches each of its machines on a channel of it.
This page is the contract for that socket. The web app, the desktop app (which runs the web
app), the iOS app and the Go client in `internal/client` (used by the MCP service and the
tests) all build against it.

It is the only way a client reaches a machine through the relay. API v1, which opened one
WebSocket per machine (`POST /api/v1/ws-ticket`, then `GET /api/v1/clients/connect?host=`),
has been removed: both paths answer 404. Nothing changed for machines or their agents.

`/api/v1/features` still lists `client_mux: true`, on every server, whatever
`OUTPOST_FEATURE_CLIENT_MUX` says (it is ignored). Clients built while v2 was behind a switch
check for that entry before they use v2, and without it would try the v1 paths. A new client
does not need to check it.

The desktop app also reaches the agent on the same computer directly, without the relay, at
`/desktop/host`. That path carries one channel per WebSocket, with the frames below minus the
channel number. It is not part of this contract.

## What a channel carries

- The relay cannot read a channel. The Noise handshake and every record after it are between
  the client and the machine.
- `GET /api/v1/hosts` lists machines and says which are online.
- A channel carries the open frame, the handshake and the encrypted records, each as
  `[kind][payload]` after the channel number. The machine sees the same frames whichever path
  the client came by.

## Opening the socket

```
POST /api/v2/ws-ticket                    -> {"ticket": "..."}
GET  /api/v2/clients/connect?ticket=...   (WebSocket upgrade)
```

The ticket is single use, short lived and good at any relay process. Buy it with the bearer
token, so the token never goes in a URL. Send `X-Outpost-Client: browser` or `ios` on the
ticket request or on the upgrade ([relay-telemetry.md](relay-telemetry.md)).

| Answer to the upgrade | Meaning | Client |
|---|---|---|
| 101 | Open. | |
| 401 | The ticket is missing, spent or expired. | Get a new ticket and try again. |
| 503 | That process is restarting. The ticket was not spent. | Try again at once with the same ticket. |

The relay's first message is `relay.hello` (below). Read it before dialling.

## Frames

Binary messages carry channels:

```
[channel: u32 big-endian][kind: u8][payload]
```

| Kind | Name | From | Payload |
|---|---|---|---|
| 5 | dial | client | `{"host": "<machine id>"}`. Opens the channel. |
| 1 | open | client | `{"v": 1, "clientId": "...", "pattern": "IK" or "KK"}`, first after the dial. |
| 2 | handshake | both | A Noise handshake message. |
| 3 | transport | both | An encrypted record. |
| 4 | close | both | A reason, as text. Ends the channel. |

A frame is at most 1 MiB plus the four-byte channel number.

Text messages are JSON-RPC 2.0 between the client and the relay (below). They are not part of
any channel.

## A channel's life

1. **Dial.** The client picks a channel number and sends a dial frame naming the machine.
   Numbers start at 1 and must go up: each dial uses a number higher than every one before it
   on that socket. A number is never reused. Breaking this closes the socket with code 1008.
2. **No answer on success.** The client may send `open` and the handshake straight after the
   dial, without waiting. The relay keeps them in order. The first thing to come back is the
   machine's handshake reply.
3. **A refusal is a close frame** on that channel, with a reason from the table below. The
   socket and its other channels are untouched.
4. **Either side ends the channel with a close frame.** The relay does not answer a close
   from the client. After a channel has ended, ignore any frame that still arrives for it; the
   relay does the same.
5. **The socket closing ends every channel.** Each machine is told its client has gone.

Several channels to the same machine are allowed. A socket may have 64 channels open at once
(`maxChannels` in `relay.hello`). A channel the client has closed no longer counts.

A channel does not end silently: unless the client closed it or the socket has gone, its last
frame is a close frame with a reason.

### Close reasons from the relay

| Reason | Meaning | Client |
|---|---|---|
| `host_offline` | No such machine, not yours, or not connected. One answer for all three. | Mark it offline. Dial again when `/api/v1/hosts` says it is online. |
| `host_gone` | The machine's socket went while the channel was open. | Mark it offline, retry with backoff. |
| `relay_moved` | This path closed and the machine is still online. | Dial again at once, on a new channel or, during a move, on the new socket (below). Show nothing. |
| `backpressure` | The channel fell too far behind, in either direction: more than 4 MiB or 256 frames waiting for the machine, or 32 MiB across the socket. | Dial again. |
| `relay_unavailable` | The relay could not look the machine up. | Dial again after a moment. |
| `too_many_channels` | The socket already has `maxChannels` open. | Close one first. |
| `protocol_error` | The dial frame could not be read. | A bug: do not retry. |

Reasons that come from the machine itself (`unknown_client`, `not_trusted`, `revoked` and the
rest) arrive the same way: a close frame on the channel.

`relay_moved` on a channel means only that channel's path moved: the machine connected at
another relay process. Dial the machine again on a new channel number and handshake again; the
outcome of a request that was in flight is unknown, as with any close.

Where to dial again depends on the socket. If the relay has not sent `relay.relocate` on it,
dial on the same socket. If it has, or if the new dial is itself refused with `relay_moved`,
this process is stopping: open a new socket and dial there. Do not dial again and again on a
socket that answers `relay_moved`.

## Messages between the client and the relay

JSON-RPC 2.0, as text messages.

### `relay.hello` (relay to client, notification)

```json
{"jsonrpc": "2.0", "method": "relay.hello", "params": {"protocol": 1, "maxChannels": 64}}
```

Always the first message. `protocol` is the version of this contract. Ignore fields you do not
know.

### `relay.relocate` (relay to client, notification)

```json
{"jsonrpc": "2.0", "method": "relay.relocate", "params": {"withinSeconds": 30}}
```

The process this socket is at is about to stop. The client should:

1. Get a new ticket and open a second socket. It lands at a process that is staying.
2. Dial each machine it needs on the second socket and handshake.
3. Switch to the new channels, then close the first socket.

While the client does this the first socket stays open. What happens to its channels depends
on where each machine is:

- A channel to a machine held by another process keeps working until the client closes it.
- A channel to a machine held by the stopping process ends with `relay_moved` as that machine
  moves, usually within a second or two of `relay.relocate`. Dial it on the second socket.

A new dial on the first socket is refused with `relay_moved`. If the client has not gone when
the time is up, each remaining channel is closed with `relay_moved` and then the socket with
code 4411. A client too slow to take those frames may see only the socket close.

Rarely a socket is opened at a process in the instant it starts to stop. The relay sends
`relay.relocate` on it straight after `relay.hello`.

### `relay.ping` (client to relay, request)

```json
{"jsonrpc": "2.0", "id": 1, "method": "relay.ping"}
{"jsonrpc": "2.0", "id": 1, "result": {}}
```

For a client that wants to know the socket is alive, for instance when the app returns to the
foreground. Optional. Any other method is answered with error `-32601`. A message to the relay
is at most 4 KiB, and a client that sends requests faster than it reads may lose answers.

The relay also sends a WebSocket ping every 25 seconds and closes a socket that has not
answered within 10. Browsers and URLSession answer these by themselves.

## Socket close codes

| Code | Meaning | Client |
|---|---|---|
| 1000, 1001, 1006 | Closed or lost. | Open a new socket, with backoff after the first try. |
| 1008 | The client broke the channel numbering. | A bug: do not retry blindly. |
| 4411 | The process stopped and the client had not moved. | Open a new socket at once. |

## What a client should watch for

- One slow machine does not stall the others at the relay: its channel is closed with
  `backpressure`. But all channels share one TCP connection, so a slow network slows all of
  them together.
- The relay does not slow one channel for another's sake: a client sending faster than its
  machine reads is not held back by the socket, and past the limits above the channel is
  closed. Anything that sends in bulk must pace itself by the machine's acknowledgements.
- Losing the socket loses every channel at once. Reconnect the socket first, then dial the
  machines the screen needs first.
- Keep per-machine state (sessions listed, a page that is open) through `relay_moved`,
  `relay.relocate` and a socket reconnect. Only `host_offline` and `host_gone` say the machine
  itself is unreachable.

## What the web client does

The web client (`web/src/outpost/relay.ts`) reaches every machine this way, except that the
desktop app reaches the machine it runs on directly (`/desktop/host`).

- One socket, opened by the first machine a page needs, with one channel per machine.
- On `relay.relocate`, on close code 4411, or after two dials of one machine in a row refused
  with `relay_moved`, it gives the socket up and ends each of its channels as `relay_moved`. Each
  machine is then dialled on a new socket, quietly. It does not hold the old channels open
  while the new ones handshake, so a request in flight at that moment is lost as it is with
  any close.
- It cannot read the answer to a failed upgrade (a browser hides it), so each try at the socket
  has a new ticket: three tries. If none opens, or the ticket request answers 404, the dial
  fails as `host_offline`, and the page tries the machine again with its usual backoff.
- When the page returns from the background or the network comes back, and when a dial has had
  no answer for 8 seconds, it sends `relay.ping` and gives the socket up if there is no answer
  in 4 seconds. A machine that has not answered a dial in 30 seconds is taken for unreachable.
- It sends a stream (terminal input) at most 1 MiB ahead of the machine's `stream.ack`, and
  uploads attachments one at a time, so it stays inside the limits above.

## Telemetry

| OTel metric | Instrument | Attributes | Meaning |
|---|---|---|---|
| `outpost.relay.mux.sockets` | Gauge | None | v2 sockets open at this process. |
| `outpost.relay.mux.channels` | Gauge | None | Channels open on them. |
| `outpost.relay.mux.dials` | Counter | `result` | Dials answered (`ok`) and refused (`failed`). |

A channel is counted as a client socket in `outpost.relay.client.connections`, at the
process that holds its machine.
