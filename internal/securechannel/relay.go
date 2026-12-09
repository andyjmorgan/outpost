package securechannel

import "encoding/binary"

// This file is what both ends of the relay's sockets share (docs/contract.md section 14): the
// frame a socket carries, and the names of the client socket.

// frameHeader is the bytes before a frame's payload. A machine's socket and a client's each
// carry several channels, so a channel's frames have its number in front:
//
//	[channel u32 big-endian][kind][payload]
const frameHeader = 5

// Frame is payload as a frame of kind on channel ch.
func Frame(ch uint32, kind byte, payload []byte) []byte {
	b := make([]byte, frameHeader, frameHeader+len(payload))
	binary.BigEndian.PutUint32(b, ch)
	b[4] = kind
	return append(b, payload...)
}

// SplitFrame takes a frame apart. The payload is part of b, not a copy. ok is false for one too
// short to name a channel and a kind.
func SplitFrame(b []byte) (ch uint32, kind byte, payload []byte, ok bool) {
	if len(b) < frameHeader {
		return 0, 0, nil, false
	}
	return binary.BigEndian.Uint32(b), b[4], b[5:], true
}

// OnChannel is Frame for what already starts with its kind: rest is the kind, then the payload.
func OnChannel(ch uint32, rest []byte) []byte {
	b := make([]byte, 4, 4+len(rest))
	binary.BigEndian.PutUint32(b, ch)
	return append(b, rest...)
}

// OffChannel undoes OnChannel: the channel, and the kind and payload after it as part of b. ok
// is as for SplitFrame, so rest is never empty.
func OffChannel(b []byte) (ch uint32, rest []byte, ok bool) {
	if len(b) < frameHeader {
		return 0, nil, false
	}
	return binary.BigEndian.Uint32(b), b[4:], true
}

// The client socket (API v2).
const (
	// TicketPath buys a ticket, and ConnectPath opens the socket with it.
	TicketPath  = "/api/v2/ws-ticket"
	ConnectPath = "/api/v2/clients/connect"
	// MethodRelayHello is the relay's first message on a socket.
	MethodRelayHello = "relay.hello"
	// CloseGoingAway is the WebSocket close code of a socket whose process is stopping: connect
	// again at once. The relay closes a machine's socket with it too.
	CloseGoingAway = 4411
)
