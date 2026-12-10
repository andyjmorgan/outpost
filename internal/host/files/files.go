// Package files answers files.*: listing, reading and writing small files inline, and streaming
// large ones over channels (files.pull, files.push) with a sha256 check.
package files

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Limits.
const (
	DefaultMaxRead = 1024 * 1024
	MaxInline      = 8 * 1024 * 1024
)

// Service holds the fence the methods resolve paths with.
type Service struct {
	Fence fence.Fence
}

// Register adds the files.* methods to r.
func (s *Service) Register(r *rpc.Router) {
	r.Handle(wire.MethodFilesList, rpc.Typed(s.List), false)
	r.Handle(wire.MethodFilesStat, rpc.Typed(s.Stat), false)
	r.Handle(wire.MethodFilesRead, rpc.Typed(s.Read), false)
	r.Handle(wire.MethodFilesWrite, rpc.Typed(s.Write), false)
	r.Handle(wire.MethodFilesMkdir, rpc.Typed(s.Mkdir), false)
	r.Handle(wire.MethodFilesRemove, rpc.Typed(s.Remove), false)
	r.Handle(wire.MethodFilesRename, rpc.Typed(s.Rename), false)
	r.Handle(wire.MethodFilesRealpath, rpc.Typed(s.Realpath), false)
	r.Handle(wire.MethodFilesPull, rpc.Typed(s.Pull), false)
	r.Handle(wire.MethodFilesPush, rpc.Typed(s.Push), false)
}

func (s *Service) path(p string, allow *bool) (string, error) {
	return s.Fence.Resolve(p, wire.Val(allow, false))
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func osError(err error, path string) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return wire.Errorf(wire.CodeNotFound, "no such file or directory: %s", path)
	case errors.Is(err, fs.ErrPermission):
		return wire.Errorf(wire.CodeAgentError, "permission denied: %s", path)
	case errors.Is(err, fs.ErrExist):
		return wire.Errorf(wire.CodeConflict, "already exists: %s", path)
	}
	return wire.Errorf(wire.CodeAgentError, "%v", err)
}

// List answers files.list.
func (s *Service) List(_ *rpc.Call, p *wire.FilesListParams) (wire.FilesListResult, error) {
	path, err := s.path(p.Path, p.AllowOutsideHome)
	if err != nil {
		return wire.FilesListResult{}, err
	}
	dirents, err := os.ReadDir(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return wire.FilesListResult{}, wire.Errorf(wire.CodeNotFound, "no such directory: %s", path)
		}
		var pe *fs.PathError
		if errors.As(err, &pe) && strings.Contains(pe.Err.Error(), "not a directory") {
			return wire.FilesListResult{}, wire.Errorf(wire.CodeBadParams, "not a directory: %s", path)
		}
		return wire.FilesListResult{}, osError(err, path)
	}
	dots := wire.Val(p.IncludeDotNames, true)
	entries := make([]wire.FileEntry, 0, len(dirents))
	for _, d := range dirents {
		if !dots && strings.HasPrefix(d.Name(), ".") {
			continue
		}
		full := filepath.Join(path, d.Name())
		entry := wire.FileEntry{Name: d.Name(), Path: full, IsSymlink: d.Type()&fs.ModeSymlink != 0}
		// Follow symlinks for isDir and size, like ls -L; a dangling one reports its own.
		st, err := os.Stat(full)
		if err != nil {
			st, err = os.Lstat(full)
		}
		if err == nil {
			entry.IsDir, entry.Size, entry.Mtime = st.IsDir(), st.Size(), ts(st.ModTime())
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return wire.FilesListResult{Path: path, Entries: entries}, nil
}

// Stat answers files.stat; a missing path is exists: false, not an error.
func (s *Service) Stat(_ *rpc.Call, p *wire.FilesPathParams) (wire.FilesStatResult, error) {
	path, err := s.path(p.Path, p.AllowOutsideHome)
	if err != nil {
		return wire.FilesStatResult{}, err
	}
	st, err := os.Stat(path)
	if err != nil {
		return wire.FilesStatResult{Path: path, Exists: false, Mode: ""}, nil
	}
	return wire.FilesStatResult{Path: path, Exists: true, IsDir: st.IsDir(), Size: st.Size(), Mode: st.Mode().String(),
		Mtime: wire.Ptr(ts(st.ModTime()))}, nil
}

// Read answers files.read; a missing file is exists: false.
func (s *Service) Read(_ *rpc.Call, p *wire.FilesReadParams) (wire.FilesReadResult, error) {
	path, err := s.path(p.Path, p.AllowOutsideHome)
	if err != nil {
		return wire.FilesReadResult{}, err
	}
	limit := wire.Val(p.MaxBytes, DefaultMaxRead)
	if limit < 1 || limit > MaxInline {
		return wire.FilesReadResult{}, wire.Errorf(wire.CodeBadParams, "maxBytes must be between 1 and %d", MaxInline)
	}
	encoding := wire.Val(p.Encoding, "utf8")
	if encoding != "utf8" && encoding != "base64" {
		return wire.FilesReadResult{}, wire.Errorf(wire.CodeBadParams, "encoding must be utf8 or base64")
	}
	// Only an ordinary file is read. Opening a pipe or a device can block for ever, or never end.
	if st, err := os.Stat(path); err == nil && !st.IsDir() && !st.Mode().IsRegular() {
		return wire.FilesReadResult{}, wire.Errorf(wire.CodeBadParams, "not an ordinary file: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return wire.FilesReadResult{Path: path, Exists: false, Encoding: encoding}, nil
		}
		return wire.FilesReadResult{}, osError(err, path)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return wire.FilesReadResult{}, osError(err, path)
	}
	if st.IsDir() {
		return wire.FilesReadResult{}, wire.Errorf(wire.CodeBadParams, "is a directory: %s", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return wire.FilesReadResult{}, osError(err, path)
	}
	out := wire.FilesReadResult{Path: path, Exists: true, Encoding: encoding, Size: st.Size(), Truncated: int64(len(data)) > limit}
	if out.Truncated {
		data = data[:limit]
	}
	if encoding == "base64" {
		out.Content = base64.StdEncoding.EncodeToString(data)
	} else {
		out.Content = strings.ToValidUTF8(string(data), string(utf8.RuneError))
	}
	return out, nil
}

// Write answers files.write: decode, write to a temp file beside the target, rename.
func (s *Service) Write(_ *rpc.Call, p *wire.FilesWriteParams) (wire.FilesWriteResult, error) {
	path, err := s.path(p.Path, p.AllowOutsideHome)
	if err != nil {
		return wire.FilesWriteResult{}, err
	}
	data, err := base64.StdEncoding.DecodeString(p.Data)
	if err != nil {
		return wire.FilesWriteResult{}, wire.Errorf(wire.CodeBadParams, "data must be base64")
	}
	if len(data) > MaxInline {
		return wire.FilesWriteResult{}, wire.Errorf(wire.CodeBadParams, "data is over %d bytes; use files.push", MaxInline)
	}
	w, err := create(path, p.Mode, wire.Val(p.Mkdirs, false))
	if err != nil {
		return wire.FilesWriteResult{}, err
	}
	if _, err := w.Write(data); err != nil {
		w.abort()
		return wire.FilesWriteResult{}, osError(err, path)
	}
	if err := w.commit(); err != nil {
		return wire.FilesWriteResult{}, err
	}
	sum := sha256.Sum256(data)
	return wire.FilesWriteResult{Path: path, Written: int64(len(data)), Sha256: hex.EncodeToString(sum[:])}, nil
}

// Mkdir answers files.mkdir.
func (s *Service) Mkdir(_ *rpc.Call, p *wire.FilesMkdirParams) (wire.FilesMkdirResult, error) {
	path, err := s.path(p.Path, p.AllowOutsideHome)
	if err != nil {
		return wire.FilesMkdirResult{}, err
	}
	mode := fs.FileMode(wire.Val(p.Mode, 0o755)) & fs.ModePerm
	if st, err := os.Stat(path); err == nil {
		if !st.IsDir() {
			return wire.FilesMkdirResult{}, wire.Errorf(wire.CodeConflict, "exists and is not a directory: %s", path)
		}
		return wire.FilesMkdirResult{Path: path, Created: false}, nil
	}
	if wire.Val(p.Parents, true) {
		err = os.MkdirAll(path, mode)
	} else {
		err = os.Mkdir(path, mode)
	}
	if err != nil {
		return wire.FilesMkdirResult{}, osError(err, path)
	}
	return wire.FilesMkdirResult{Path: path, Created: true}, nil
}

// Remove answers files.remove.
func (s *Service) Remove(_ *rpc.Call, p *wire.FilesRemoveParams) (wire.FilesRemoveResult, error) {
	path, err := s.path(p.Path, p.AllowOutsideHome)
	if err != nil {
		return wire.FilesRemoveResult{}, err
	}
	if path == s.Fence.Home || path == "/" {
		return wire.FilesRemoveResult{}, wire.Errorf(wire.CodeBadParams, "refusing to remove %s", path)
	}
	// Removing a directory that holds the agent's state directory would remove that too.
	if err := s.Fence.Encloses(path); err != nil {
		return wire.FilesRemoveResult{}, err
	}
	st, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return wire.FilesRemoveResult{Path: path, Existed: false}, nil
		}
		return wire.FilesRemoveResult{}, osError(err, path)
	}
	if st.IsDir() && wire.Val(p.Recursive, false) {
		err = os.RemoveAll(path)
	} else {
		err = os.Remove(path)
	}
	if err != nil {
		if st.IsDir() && !wire.Val(p.Recursive, false) {
			return wire.FilesRemoveResult{}, wire.Errorf(wire.CodeConflict, "directory not empty (pass recursive): %s", path)
		}
		return wire.FilesRemoveResult{}, osError(err, path)
	}
	return wire.FilesRemoveResult{Path: path, Existed: true}, nil
}

// Rename answers files.rename: give a file or folder a new name in the same folder. An existing
// name is refused rather than replaced (os.Rename would replace a file on Windows and Unix alike).
func (s *Service) Rename(_ *rpc.Call, p *wire.FilesRenameParams) (wire.FilesRenameResult, error) {
	path, err := s.path(p.Path, p.AllowOutsideHome)
	if err != nil {
		return wire.FilesRenameResult{}, err
	}
	name := p.Name
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return wire.FilesRenameResult{}, wire.Errorf(wire.CodeBadParams, "a new name is one name, without a folder: %q", name)
	}
	dir := filepath.Dir(path)
	if path == s.Fence.Home || path == "/" || path == dir {
		return wire.FilesRenameResult{}, wire.Errorf(wire.CodeBadParams, "refusing to rename %s", path)
	}
	// Renaming a folder that holds the agent's state directory would move that too.
	if err := s.Fence.Encloses(path); err != nil {
		return wire.FilesRenameResult{}, err
	}
	to, err := s.path(filepath.Join(dir, name), p.AllowOutsideHome)
	if err != nil {
		return wire.FilesRenameResult{}, err
	}
	if _, err := os.Lstat(path); err != nil {
		return wire.FilesRenameResult{}, osError(err, path)
	}
	if to == path {
		return wire.FilesRenameResult{Path: path, To: to}, nil
	}
	// A name differing only in case is the same entry on a case-insensitive disk: rename it.
	if st, err := os.Lstat(to); err == nil {
		if from, _ := os.Lstat(path); from == nil || !os.SameFile(st, from) {
			return wire.FilesRenameResult{}, wire.Errorf(wire.CodeConflict, "already exists: %s", to)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return wire.FilesRenameResult{}, osError(err, to)
	}
	if err := os.Rename(path, to); err != nil {
		return wire.FilesRenameResult{}, osError(err, path)
	}
	return wire.FilesRenameResult{Path: path, To: to}, nil
}

// Realpath answers files.realpath; a missing path resolves as far as it exists.
func (s *Service) Realpath(_ *rpc.Call, p *wire.FilesPathParams) (wire.FilesRealpathResult, error) {
	path, err := s.path(p.Path, p.AllowOutsideHome)
	if err != nil {
		return wire.FilesRealpathResult{}, err
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return wire.FilesRealpathResult{Path: real, Exists: true}, nil
	}
	return wire.FilesRealpathResult{Path: path, Exists: false}, nil
}

// Pull answers files.pull: hash the file, answer with its channel, size and sha256, then stream
// it and send eof.
func (s *Service) Pull(c *rpc.Call, p *wire.FilesPullParams) (wire.FilesPullResult, error) {
	path, err := s.path(p.Path, p.AllowOutsideHome)
	if err != nil {
		return wire.FilesPullResult{}, err
	}
	// Only an ordinary file is pulled. Opening a pipe or a device can block for ever, or never end.
	if st, err := os.Stat(path); err == nil && !st.IsDir() && !st.Mode().IsRegular() {
		return wire.FilesPullResult{}, wire.Errorf(wire.CodeBadParams, "not an ordinary file: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return wire.FilesPullResult{}, osError(err, path)
	}
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		f.Close()
		if err == nil {
			return wire.FilesPullResult{}, wire.Errorf(wire.CodeBadParams, "is a directory: %s", path)
		}
		return wire.FilesPullResult{}, osError(err, path)
	}
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		return wire.FilesPullResult{}, osError(err, path)
	}
	ch, err := c.Mux.Open(channel.Options{})
	if err != nil {
		f.Close()
		return wire.FilesPullResult{}, err
	}
	c.After(func() {
		go func() {
			defer f.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() {
				select {
				case <-ch.Done():
				case <-c.Mux.Done():
				}
				cancel()
			}()
			buf := make([]byte, wire.StreamChunk)
			var sent int64
			for sent < size {
				n, err := f.Read(buf[:min(int64(len(buf)), size-sent)])
				if n > 0 {
					if werr := ch.Write(ctx, buf[:n]); werr != nil {
						return
					}
					sent += int64(n)
				}
				if err != nil {
					if sent < size {
						ch.Fail(wire.CodeAgentError, "file changed while pulling: "+errString(err))
					}
					break
				}
			}
			if sent == size && ch.CloseWrite() == nil {
				_ = ch.WaitAcked(ctx)
			}
			ch.Close()
		}()
	})
	return wire.FilesPullResult{Path: path, Channel: ch.ID, Size: size, Sha256: hex.EncodeToString(h.Sum(nil))}, nil
}

func errString(err error) string {
	if errors.Is(err, io.EOF) {
		return "unexpected end of file"
	}
	return err.Error()
}

// Push answers files.push: open an inbound channel; on its eof check size and sha256, rename the
// file into place and send files.push.done (with error set and nothing renamed on a mismatch).
func (s *Service) Push(c *rpc.Call, p *wire.FilesPushParams) (wire.FilesPushResult, error) {
	path, err := s.path(p.Path, p.AllowOutsideHome)
	if err != nil {
		return wire.FilesPushResult{}, err
	}
	if p.Size < 0 {
		return wire.FilesPushResult{}, wire.Errorf(wire.CodeBadParams, "size must be non-negative")
	}
	want := strings.ToLower(p.Sha256)
	if len(want) != 64 {
		return wire.FilesPushResult{}, wire.Errorf(wire.CodeBadParams, "sha256 must be 64 hex characters")
	}
	w, err := create(path, p.Mode, wire.Val(p.Mkdirs, false))
	if err != nil {
		return wire.FilesPushResult{}, err
	}
	ch, err := c.Mux.Open(channel.Options{Inbound: true})
	if err != nil {
		w.abort()
		return wire.FilesPushResult{}, err
	}
	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-ch.Done():
			case <-c.Mux.Done():
			}
			cancel()
		}()
		h := sha256.New()
		var written int64
		done := func(e *wire.Error) {
			params := wire.FilesPushDoneParams{Channel: ch.ID, Path: path, Ok: e == nil, Written: written, Sha256: hex.EncodeToString(h.Sum(nil))}
			if e != nil {
				params.Error = &wire.WireError{Code: int64(e.Code), Message: e.Message}
			}
			_ = c.Mux.Notify(wire.MethodFilesPushDone, params)
		}
		for {
			data, err := ch.Read(ctx)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				// The channel failed or the socket went: nothing lands.
				w.abort()
				return
			}
			if written+int64(len(data)) > p.Size {
				w.abort()
				ch.Fail(wire.CodeBadParams, "more data than the declared size")
				done(wire.Errorf(wire.CodeBadParams, "more data than the declared size %d", p.Size))
				return
			}
			if _, err := w.Write(data); err != nil {
				w.abort()
				ch.Fail(wire.CodeAgentError, err.Error())
				done(wire.Errorf(wire.CodeAgentError, "write failed: %v", err))
				return
			}
			h.Write(data)
			written += int64(len(data))
			ch.Ack(len(data))
		}
		ch.Close()
		got := hex.EncodeToString(h.Sum(nil))
		switch {
		case written != p.Size:
			w.abort()
			done(wire.Errorf(wire.CodeBadParams, "size mismatch: declared %d, received %d", p.Size, written))
		case got != want:
			w.abort()
			done(wire.Errorf(wire.CodeBadParams, "sha256 mismatch: declared %s, received %s", want, got))
		default:
			if err := w.commit(); err != nil {
				done(rpc.AsWireError(err))
				return
			}
			done(nil)
		}
	}()
	return wire.FilesPushResult{Path: path, Channel: ch.ID}, nil
}

// atomicFile is a temp file beside its target, renamed into place on commit.
type atomicFile struct {
	*os.File
	target string
}

func create(path string, mode *int64, mkdirs bool) (*atomicFile, error) {
	dir := filepath.Dir(path)
	if mkdirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, osError(err, dir)
		}
	}
	perm := fs.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		if st.IsDir() {
			return nil, wire.Errorf(wire.CodeConflict, "is a directory: %s", path)
		}
		perm = st.Mode().Perm()
	}
	if mode != nil {
		perm = fs.FileMode(*mode) & fs.ModePerm
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".outpost-*")
	if err != nil {
		return nil, osError(err, dir)
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, osError(err, path)
	}
	return &atomicFile{File: f, target: path}, nil
}

func (a *atomicFile) abort() {
	a.Close()
	os.Remove(a.Name())
}

func (a *atomicFile) commit() error {
	if err := a.Sync(); err != nil {
		a.abort()
		return osError(err, a.target)
	}
	if err := a.Close(); err != nil {
		os.Remove(a.Name())
		return osError(err, a.target)
	}
	if err := os.Rename(a.Name(), a.target); err != nil {
		os.Remove(a.Name())
		return osError(err, a.target)
	}
	return nil
}
