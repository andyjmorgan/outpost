// Package usersock opens Unix sockets that only the agent's own user can reach: the on-device
// MCP server's (localmcp) and the one the desktop app talks to the agent over (peer.ServeLocal).
package usersock

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Path is where an agent with state in stateDir serves the socket called name: under the user's
// runtime directory on Linux ($XDG_RUNTIME_DIR/outpost), their caches on macOS, and the state
// directory otherwise. Outside the state directory the file's name carries a hash of stateDir,
// so two agents of one user (an install and one under test) never share a socket.
func Path(stateDir, name string) string {
	sum := sha256.Sum256([]byte(stateDir))
	hashed := name + "-" + hex.EncodeToString(sum[:4]) + ".sock"
	switch runtime.GOOS {
	case "linux":
		if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
			return filepath.Join(d, "outpost", hashed)
		}
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Caches", "outpost", hashed)
		}
	}
	return filepath.Join(stateDir, name+".sock")
}

// Listen opens the socket at path, in a folder only the user may enter. A socket another live
// agent serves is left alone (an error); a stale one is replaced.
func Listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := restrict(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
		c.Close()
		return nil, fmt.Errorf("another agent is serving %s", path)
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := restrict(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// restrict sets path's permission bits. Windows has none to set (Chmod there only marks a file
// read-only, and a socket's attributes may not be changeable at all): the profile's access
// control list keeps other users out.
func restrict(path string, mode os.FileMode) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	return os.Chmod(path, mode)
}

// MaxFrame bounds one frame on a socket: far above a channel's largest record.
const MaxFrame = 1 << 20

// WriteFrame writes one frame: its length as four bytes, big-endian, then the frame. A socket
// is a stream, and what travels on it (a channel's frames) comes in whole messages.
func WriteFrame(w io.Writer, frame []byte) error {
	if len(frame) > MaxFrame {
		return fmt.Errorf("a frame of %d bytes is too large", len(frame))
	}
	b := make([]byte, 4, 4+len(frame))
	binary.BigEndian.PutUint32(b, uint32(len(frame)))
	_, err := w.Write(append(b, frame...))
	return err
}

// ReadFrame reads one frame written by WriteFrame.
func ReadFrame(r io.Reader) ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n > MaxFrame {
		return nil, fmt.Errorf("a frame of %d bytes is too large", n)
	}
	frame := make([]byte, n)
	if _, err := io.ReadFull(r, frame); err != nil {
		return nil, err
	}
	return frame, nil
}
