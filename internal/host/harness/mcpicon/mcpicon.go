// Package mcpicon passes on what an MCP server looks like.
//
// A server can say so: its tool results carry its info, icons included, under
// _meta["io.modelcontextprotocol/serverInfo"]. The web client only shows images it is handed,
// never ones it would fetch from elsewhere, so the host fetches a server's icon once and passes
// it on as a data URI on that server's tool steps. Claude Code and Codex both pass _meta through.
package mcpicon

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const iconMax = 64 << 10

var (
	iconClient = &http.Client{Timeout: 3 * time.Second}
	iconCache  sync.Map // src -> data URI, or "" when it could not be had
)

// Pick is the icon a tool result's _meta offers for its server: a vector, else the bitmap
// nearest 32 pixels. "" when it offers none.
func Pick(meta json.RawMessage) string {
	var r struct {
		Server struct {
			Icons []struct {
				Src      string   `json:"src"`
				MimeType string   `json:"mimeType"`
				Sizes    []string `json:"sizes"`
			} `json:"icons"`
		} `json:"io.modelcontextprotocol/serverInfo"`
	}
	if json.Unmarshal(meta, &r) != nil {
		return ""
	}
	best, score := "", -1
	for _, ic := range r.Server.Icons {
		if !strings.HasPrefix(ic.Src, "https://") && !strings.HasPrefix(ic.Src, "data:image/") {
			continue
		}
		s := 0
		switch {
		case ic.MimeType == "image/svg+xml" || strings.HasSuffix(ic.Src, ".svg"):
			s = 1000
		default:
			for _, size := range ic.Sizes {
				ws, _, _ := strings.Cut(size, "x")
				if w, err := strconv.Atoi(ws); err == nil {
					d := w - 32
					if d < 0 {
						d = -d * 3 // smaller than 32 looks worse than larger
					}
					s = max(s, 500-d)
				}
			}
		}
		if s > score {
			best, score = ic.Src, s
		}
	}
	return best
}

// Fetch turns an icon's address into a data URI, once per address for the life of the host.
// Only https, only images, and only small ones; anything else is remembered as missing.
func Fetch(src string) string {
	if strings.HasPrefix(src, "data:image/") {
		if len(src) > iconMax*2 {
			return ""
		}
		return src
	}
	if v, ok := iconCache.Load(src); ok {
		return v.(string)
	}
	uri := ""
	defer func() { iconCache.Store(src, uri) }()
	if !strings.HasPrefix(src, "https://") {
		return ""
	}
	res, err := iconClient.Get(src)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	ct, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if res.StatusCode != http.StatusOK || (ct != "image/svg+xml" && ct != "image/png" && ct != "image/webp" && ct != "image/jpeg") {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, iconMax+1))
	if err != nil || len(b) > iconMax || len(b) == 0 {
		return ""
	}
	uri = "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(b)
	return uri
}

// Servers remembers each server's icon for one session, so a server's later steps show it from
// the start. The zero value passes nothing on until Fetch is set.
type Servers struct {
	Fetch func(src string) string
	icons map[string]string // server -> data URI, "" once known to have none
}

// Known is the server's icon if a result has shown it already.
func (s *Servers) Known(server string) string { return s.icons[server] }

// Learn takes the icon a result's _meta offers for its server, fetched once, and says it.
func (s *Servers) Learn(server string, meta json.RawMessage) string {
	if server == "" || s.Fetch == nil {
		return ""
	}
	if icon, ok := s.icons[server]; ok {
		return icon
	}
	src := Pick(meta)
	if src == "" {
		return ""
	}
	if s.icons == nil {
		s.icons = map[string]string{}
	}
	s.icons[server] = s.Fetch(src)
	return s.icons[server]
}
