package server

import (
	"context"
	"strconv"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// refusedStream is the answering end of a mesh stream that nothing should be attached to: it
// records whether the process accepted it (sent its header) or sent anything at all.
type refusedStream struct {
	grpc.ServerStream
	ctx      context.Context
	accepted bool
	sent     int
}

func (r *refusedStream) Context() context.Context     { return r.ctx }
func (r *refusedStream) SendHeader(metadata.MD) error { r.accepted = true; return nil }
func (r *refusedStream) SetHeader(metadata.MD) error  { return nil }
func (r *refusedStream) SetTrailer(metadata.MD)       {}
func (r *refusedStream) SendMsg(any) error            { r.sent++; return nil }
func (r *refusedStream) RecvMsg(any) error            { <-r.ctx.Done(); return r.ctx.Err() }

// The mesh port is a trust boundary between relay processes: a caller must name this process,
// carry its mesh token, and name a machine connected here under the right account and
// connection generation. A machine-to-machine link must also come from another, valid
// machine. Every refusal happens before anything is attached to the machine's socket.
func TestTheMeshRefusesCallersItShouldNotTrust(t *testing.T) {
	c := newCluster(t, 1)
	c.enrol("alice", "box-a")
	c.machine(0, "alice", "box-a", newKey(t))
	s := c.s[0]
	h := c.conn(0, "box-a")
	if h == nil {
		t.Fatal("box-a is not connected")
	}
	gen := strconv.FormatInt(h.gen.Load(), 10)
	good := map[string]string{"pod": s.pod.ID, "token": s.pod.MeshToken, "kind": meshLink,
		"device": "box-a", "gen": gen, "owner": "alice", "src": "box-b"}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for key, val := range good {
			m[key] = val
		}
		m[k] = v
		return m
	}
	cases := []struct {
		name string
		md   map[string]string
		want codes.Code
	}{
		{"another process's id", with("pod", "pod-elsewhere"), codes.Aborted},
		{"no mesh token", with("token", ""), codes.Unauthenticated},
		{"a wrong mesh token", with("token", s.pod.MeshToken+"x"), codes.Unauthenticated},
		{"a machine of another account", with("owner", "mallory"), codes.NotFound},
		{"an older connection of the machine", with("gen", strconv.FormatInt(h.gen.Load()-1, 10)), codes.NotFound},
		{"a machine not connected here", with("device", "box-z"), codes.NotFound},
		{"a link from the machine to itself", with("src", "box-a"), codes.PermissionDenied},
		{"a link from no machine", with("src", ""), codes.PermissionDenied},
		{"a link from a malformed id", with("src", "box b/../x"), codes.PermissionDenied},
		{"an unknown channel kind", with("kind", "shell"), codes.InvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ss := &refusedStream{ctx: metadata.NewIncomingContext(ctx, metadata.New(tc.md))}
			err := s.mesh.serve(nil, ss)
			if got := status.Code(err); got != tc.want {
				t.Fatalf("serve = %v (%v), want %v", got, err, tc.want)
			}
			if ss.accepted || ss.sent != 0 {
				t.Fatalf("a refused stream was accepted (%v) or sent %d frames", ss.accepted, ss.sent)
			}
		})
	}
	h.mu.Lock()
	links := len(h.links)
	h.mu.Unlock()
	if links != 0 {
		t.Fatalf("refused streams left %d links on box-a", links)
	}
}
