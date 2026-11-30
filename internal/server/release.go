package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// AgentRelease is what GET /api/v1/agent/latest answers: the version of the agent binaries this
// server ships and a SHA-256 of each. An installed agent follows it to keep itself current
// (internal/host/update reads the same shape).
type AgentRelease struct {
	Version string       `json:"version"`
	Assets  []AgentAsset `json:"assets"`
}

// AgentAsset is one binary under /download/.
type AgentAsset struct {
	Name   string `json:"name"`
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// agentRelease describes the binaries in a downloads directory. The version is the directory's
// VERSION file (the image build writes it); digests are computed here, once per file change.
type agentRelease struct {
	dir string
	mu  sync.Mutex
	sum map[string]hashed
}

type hashed struct {
	size   int64
	mod    time.Time
	sha256 string
}

func (a *agentRelease) digest(name string, fi os.FileInfo) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if h, ok := a.sum[name]; ok && h.size == fi.Size() && h.mod.Equal(fi.ModTime()) {
		return h.sha256, nil
	}
	f, err := os.Open(filepath.Join(a.dir, name))
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	if a.sum == nil {
		a.sum = map[string]hashed{}
	}
	sum := hex.EncodeToString(h.Sum(nil))
	a.sum[name] = hashed{fi.Size(), fi.ModTime(), sum}
	return sum, nil
}

// current reads the directory. ok is false when it holds no version or no binaries.
func (a *agentRelease) current() (AgentRelease, bool) {
	version, err := os.ReadFile(filepath.Join(a.dir, "VERSION"))
	rel := AgentRelease{Version: strings.TrimSpace(string(version)), Assets: []AgentAsset{}}
	if err != nil || rel.Version == "" {
		return rel, false
	}
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return rel, false
	}
	for _, e := range entries {
		m := downloadName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		sum, err := a.digest(e.Name(), fi)
		if err != nil {
			continue
		}
		rel.Assets = append(rel.Assets, AgentAsset{Name: e.Name(), OS: m[1], Arch: m[2], Size: fi.Size(), SHA256: sum})
	}
	return rel, len(rel.Assets) > 0
}

func (a *agentRelease) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rel, ok := a.current()
	if !ok {
		http.Error(w, "this server ships no versioned agent", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	_ = json.NewEncoder(w).Encode(rel)
}
