package codex

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6455's accept key
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

// WebSocket over the stdio of `codex app-server proxy` (RFC 6455 framing, as codex_remote.py's
// mask_frame / FrameParser): the agent is the client, so its frames are masked.

const (
	opCont   = 0x0
	opText   = 0x1
	opBinary = 0x2
	opClose  = 0x8
	opPing   = 0x9
	opPong   = 0xA
	wsGUID   = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
)

// MessageLimit caps one app-server message (items can carry whole files).
const MessageLimit = 64 * 1024 * 1024

// maskFrame builds one final client frame.
func maskFrame(payload []byte, opcode byte) []byte {
	n := len(payload)
	head := []byte{0x80 | opcode}
	switch {
	case n < 126:
		head = append(head, 0x80|byte(n))
	case n < 65536:
		head = append(head, 0x80|126, byte(n>>8), byte(n))
	default:
		head = append(head, 0x80|127)
		head = binary.BigEndian.AppendUint64(head, uint64(n))
	}
	var mask [4]byte
	_, _ = rand.Read(mask[:])
	out := make([]byte, 0, len(head)+4+n)
	out = append(out, head...)
	out = append(out, mask[:]...)
	for i, c := range payload {
		out = append(out, c^mask[i&3])
	}
	return out
}

type frame struct {
	op      byte
	payload []byte
}

// frameParser reads the server's frames, joining fragments.
type frameParser struct {
	r      *bufio.Reader
	frag   []byte
	fragOp byte
}

// next returns the next complete message or control frame.
func (p *frameParser) next() (frame, error) {
	for {
		var h [2]byte
		if _, err := io.ReadFull(p.r, h[:]); err != nil {
			return frame{}, err
		}
		fin, op, masked := h[0]&0x80 != 0, h[0]&0x0F, h[1]&0x80 != 0
		n := uint64(h[1] & 0x7F)
		switch n {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(p.r, b[:]); err != nil {
				return frame{}, err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(p.r, b[:]); err != nil {
				return frame{}, err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		if n > MessageLimit || uint64(len(p.frag))+n > MessageLimit {
			return frame{}, fmt.Errorf("app-server message over %d bytes", MessageLimit)
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(p.r, mask[:]); err != nil {
				return frame{}, err
			}
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(p.r, payload); err != nil {
			return frame{}, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= mask[i&3]
			}
		}
		switch op {
		case opCont, opText, opBinary:
			if op != opCont {
				p.fragOp = op
				p.frag = p.frag[:0]
			}
			p.frag = append(p.frag, payload...)
			if fin {
				out := frame{op: p.fragOp, payload: p.frag}
				p.frag = nil
				return out, nil
			}
		default:
			return frame{op: op, payload: payload}, nil
		}
	}
}

// handshake upgrades the proxy's stdio: GET /rpc with a fresh key, then a 101 whose accept key
// matches.
func handshake(w io.Writer, r *bufio.Reader) error {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	key := base64.StdEncoding.EncodeToString(raw[:])
	req := "GET /rpc HTTP/1.1\r\nHost: codex-app-server\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + key + "\r\n\r\n"
	if _, err := io.WriteString(w, req); err != nil {
		return err
	}
	var head strings.Builder
	for !strings.HasSuffix(head.String(), "\r\n\r\n") {
		line, err := r.ReadString('\n')
		head.WriteString(line)
		if err != nil {
			return fmt.Errorf("handshake: %w", err)
		}
		if head.Len() > 64*1024 {
			return errors.New("handshake: response head too long")
		}
	}
	status, _, _ := strings.Cut(head.String(), "\r\n")
	if !strings.Contains(status, " 101 ") {
		return fmt.Errorf("handshake: %s", strings.TrimSpace(status))
	}
	sum := sha1.Sum([]byte(key + wsGUID)) //nolint:gosec
	if !strings.Contains(head.String(), base64.StdEncoding.EncodeToString(sum[:])) {
		return errors.New("handshake: bad Sec-WebSocket-Accept from app-server proxy")
	}
	return nil
}
