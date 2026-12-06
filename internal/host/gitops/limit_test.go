//go:build unix

// They stand a shell script in for git.

package gitops

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// A head holds its cap and no more, tells its owner once when more comes, and fails that write
// so whatever is copying into it stops.
func TestAHeadKeepsOnlyItsCap(t *testing.T) {
	told := 0
	h := &head{max: 10, over: func() { told++ }}
	if n, err := h.Write([]byte("12345678")); n != 8 || err != nil {
		t.Fatalf("under the cap: %d, %v", n, err)
	}
	if n, err := h.Write([]byte("9abcdef")); n != 2 || !errors.Is(err, errOverflow) {
		t.Fatalf("over the cap: %d, %v", n, err)
	}
	if _, err := h.Write([]byte("more")); !errors.Is(err, errOverflow) {
		t.Fatalf("after the cap: %v", err)
	}
	if h.buf.String() != "123456789a" || !h.full || told != 1 {
		t.Fatalf("kept %q, full %v, told %d times", h.buf.String(), h.full, told)
	}
	exact := &head{max: 4, over: func() { t.Fatal("told about output that fits") }}
	if n, err := exact.Write([]byte("1234")); n != 4 || err != nil || exact.full {
		t.Fatalf("exactly the cap: %d, %v, full %v", n, err, exact.full)
	}
}

// fakeGit puts a script named git first on PATH. Its diff prints 48 MiB and then lingers, as a
// git with far more to say would; its status prints more than any command may.
func fakeGit(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
case " $* " in
*" rev-parse --show-toplevel "*) pwd ;;
*" rev-parse --verify --quiet HEAD "*) exit 0 ;;
*" config --name-only "*) exit 1 ;;
*" diff "*) head -c 50331648 /dev/zero | tr '\0' 'x'; sleep 20 ;;
*" status "*) head -c 20971520 /dev/zero | tr '\0' 'x' ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A diff far larger than what is shown is not read whole and then cut: git is stopped at the
// cap, so the call costs the cap in memory and returns at once, and the caller still gets the
// first maxBytes marked truncated.
func TestAHugeDiffStopsGitAtTheCap(t *testing.T) {
	r := newRepo(t)
	fakeGit(t)
	began := time.Now()
	res, err := r.svc.Diff(r.call, &wire.GitDiffParams{Cwd: "work", MaxBytes: wire.Ptr(int64(4096))})
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Fatalf("the diff was read to its end (%s): git was not stopped at the cap", took)
	}
	if diff := wire.Val(res.Diff, ""); len(diff) != 4096 || !wire.Val(res.Truncated, false) || strings.Trim(diff, "x") != "" {
		t.Fatalf("%d bytes, truncated %v", len(diff), wire.Val(res.Truncated, false))
	}
	// What a caller asks for is bounded too, so it cannot ask for the whole of it.
	res, err = r.svc.Diff(r.call, &wire.GitDiffParams{Cwd: "work", MaxBytes: wire.Ptr(int64(1) << 40)})
	if err != nil {
		t.Fatal(err)
	}
	if diff := wire.Val(res.Diff, ""); len(diff) != MaxDiffBytes || !wire.Val(res.Truncated, false) {
		t.Fatalf("asked for everything: %d bytes, truncated %v", len(diff), wire.Val(res.Truncated, false))
	}
}

// A command whose output is parsed, not shown, has no use for a part of it: over the cap it is
// stopped and the call fails, where it used to hold all of it.
func TestOutputOverTheCapIsAnError(t *testing.T) {
	r := newRepo(t)
	fakeGit(t)
	_, err := r.svc.Status(r.call, &wire.GitCwdParams{Cwd: "work"})
	var we *wire.Error
	if !errors.As(err, &we) || !strings.Contains(we.Message, "printed more than") {
		t.Fatalf("a status of 20 MiB: %v", err)
	}
	rc, out, _, err := r.svc.runGitUpTo(r.call.Ctx, r.dir, Timeout, 100, nil, nil, "status")
	if err != nil || rc != 0 || len(out) != 100 {
		t.Fatalf("keeping 100 bytes: rc %d, %d bytes, %v", rc, len(out), err)
	}
}

// A real diff is cut where it was before: at maxBytes, on a character boundary, and one that
// fits is whole.
func TestARealDiffIsCutAtMaxBytes(t *testing.T) {
	r := newRepo(t)
	r.write("big.txt", "start\n")
	r.commit("seed")
	r.write("big.txt", "start\n"+strings.Repeat("a line of é text\n", 4000))
	whole, err := r.svc.Diff(r.call, &wire.GitDiffParams{Cwd: "work"})
	if err != nil {
		t.Fatal(err)
	}
	full := wire.Val(whole.Diff, "")
	if whole.Truncated != nil || !strings.HasSuffix(full, "+a line of é text\n") {
		t.Fatalf("a diff that fits: truncated %v, %d bytes", whole.Truncated, len(full))
	}
	for _, limit := range []int64{1, 200, 201, 202, int64(len(full)) - 1} {
		res, err := r.svc.Diff(r.call, &wire.GitDiffParams{Cwd: "work", MaxBytes: &limit})
		if err != nil {
			t.Fatal(err)
		}
		diff := wire.Val(res.Diff, "")
		if !wire.Val(res.Truncated, false) || int64(len(diff)) > limit || int64(len(diff)) < limit-1 || !strings.HasPrefix(full, diff) {
			t.Fatalf("maxBytes %d: truncated %v, %d bytes", limit, wire.Val(res.Truncated, false), len(diff))
		}
	}
	exact := int64(len(full))
	res, err := r.svc.Diff(r.call, &wire.GitDiffParams{Cwd: "work", MaxBytes: &exact})
	if err != nil || res.Truncated != nil || wire.Val(res.Diff, "") != full {
		t.Fatalf("maxBytes exactly the diff's size: truncated %v, %v", res.Truncated, err)
	}
}
