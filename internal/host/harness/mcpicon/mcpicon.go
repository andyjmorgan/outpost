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
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

const iconMax = 24 << 10

var (
	// The address comes from a tool server, so the host only goes to public addresses, over
	// https all the way: never to itself or its own network, not even by a redirect.
	iconClient = &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         (&net.Dialer{Timeout: 3 * time.Second, Control: publicOnly}).DialContext,
			TLSHandshakeTimeout: 3 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || req.URL.Scheme != "https" {
				return errors.New("not followed")
			}
			return nil
		},
	}
	iconCache sync.Map // src -> data URI, or "" when it could not be had
	// Shared address space (100.64.0.0/10): carrier NAT and Tailscale, never the public internet.
	cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}
	// public says whether an address may be fetched from; tests widen it to their own server.
	public = func(ip net.IP) bool {
		return !(cgnat.Contains(ip) || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast())
	}
)

// publicOnly refuses a connection to anything but a public address, checked on the address
// actually dialled so a name that resolves somewhere private is refused too.
func publicOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || !public(ip) {
		return errors.New("icon address is not public")
	}
	return nil
}

// Icon is a server's icon for a light background, and its own for a dark one where it has one.
type Icon struct {
	Light, Dark string
}

// Pick is the icon a tool result's _meta offers for its server, for each theme: a vector, else
// the bitmap nearest 32 pixels. An icon with no theme serves the light one; Dark is set only for
// an icon marked dark, and Light falls back to it.
func Pick(meta json.RawMessage) Icon {
	var r struct {
		Server struct {
			Icons []struct {
				Src      string   `json:"src"`
				MimeType string   `json:"mimeType"`
				Sizes    []string `json:"sizes"`
				Theme    string   `json:"theme"`
			} `json:"icons"`
		} `json:"io.modelcontextprotocol/serverInfo"`
	}
	if json.Unmarshal(meta, &r) != nil {
		return Icon{}
	}
	var picked Icon
	score := map[bool]int{false: -1, true: -1}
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
		dark := ic.Theme == "dark"
		if s > score[dark] {
			score[dark] = s
			if dark {
				picked.Dark = ic.Src
			} else {
				picked.Light = ic.Src
			}
		}
	}
	if picked.Light == "" {
		picked.Light, picked.Dark = picked.Dark, ""
	}
	return picked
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

// Attach puts the icon on a tool step's body unless that would make the body too big to keep:
// a picture is never worth losing the step's input and output for. The dark one goes first.
func Attach(body map[string]any, icon Icon) {
	if icon.Light == "" {
		return
	}
	body["icon"] = icon.Light
	if icon.Dark != "" {
		body["iconDark"] = icon.Dark
		if b, err := json.Marshal(body); err != nil || len(b) > session.MaxItemBody {
			delete(body, "iconDark")
		}
	}
	if b, err := json.Marshal(body); err != nil || len(b) > session.MaxItemBody {
		delete(body, "icon")
	}
}

// Detach takes the icon off a body, to be attached again once the body has changed.
func Detach(body map[string]any) Icon {
	light, _ := body["icon"].(string)
	dark, _ := body["iconDark"].(string)
	delete(body, "icon")
	delete(body, "iconDark")
	return Icon{light, dark}
}

// Servers remembers each server's icon for one session, so a server's later steps show it. The
// icon is fetched in the background, so a slow or missing picture never holds up the session:
// the step that first offers it goes on without, and the steps after it carry it. The zero value
// passes nothing on until Fetch is set.
type Servers struct {
	Fetch func(src string) string
	mu    sync.Mutex
	icons map[string]Icon // server -> data URIs, empty while fetching or once known to have none
}

// Known is the server's icon if it has been fetched.
func (s *Servers) Known(server string) Icon {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.icons[server]
}

// Learn takes the icon a result's _meta offers for its server and fetches it once, in the
// background. It says the icon if it is already to hand.
func (s *Servers) Learn(server string, meta json.RawMessage) Icon {
	if server == "" || s.Fetch == nil {
		return Icon{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if icon, ok := s.icons[server]; ok {
		return icon
	}
	src := Pick(meta)
	if src.Light == "" {
		return Icon{}
	}
	if s.icons == nil {
		s.icons = map[string]Icon{}
	}
	s.icons[server] = Icon{}
	go func() {
		icon := Icon{Light: s.Fetch(src.Light)}
		if icon.Light != "" && src.Dark != "" {
			icon.Dark = s.Fetch(src.Dark)
		}
		s.mu.Lock()
		s.icons[server] = icon
		s.mu.Unlock()
	}()
	return Icon{}
}
