package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// hostInstall is how the desktop app puts the host agent on this computer. The page asks for
// it (/desktop/local-host); the app downloads the agent from the server it already trusts, runs
// enrol, and then install. enrol's device code stays here. The page never supplies a URL or a
// command. install registers a per-user service, so the host is not a child of the app and
// keeps running after the app quits.
type hostInstall struct {
	origin string

	fetch hostFetch
	exec  hostExec
	place func() (string, error)
	open  func(string) error

	mu      sync.Mutex
	gen     int
	stop    context.CancelFunc
	phase   string // idle, downloading, approval, installing, ready, error
	code    string
	link    string
	problem string
}

// hostFetch writes the host binary to dest. hostExec runs it. onLine receives each line of
// its output, and may be nil.
type hostFetch func(ctx context.Context, dest string) error
type hostExec func(ctx context.Context, bin string, args []string, extraEnv []string, onLine func(string)) error

// hostInstallStatus is what GET and POST /desktop/local-host answer. The verification URL is
// not included: Open asks the app to open the one it read, rather than one the page names.
type hostInstallStatus struct {
	Phase    string `json:"phase"`
	UserCode string `json:"userCode,omitempty"`
	Error    string `json:"error,omitempty"`
}

// maxHostBytes is more than a host agent and less than a disk-filling answer.
const maxHostBytes = 64 << 20

// userCode is the device-grant code enrol prints on its own line (ABCD-1234). A line with more
// than one hyphen, such as a device id, does not match.
var userCode = regexp.MustCompile(`^[A-Z0-9]{4,8}-[A-Z0-9]{4,8}$`)

func newHostInstall(origin string, fetch hostFetch, exec hostExec, open func(string) error) *hostInstall {
	return &hostInstall{origin: strings.TrimRight(origin, "/"), fetch: fetch, exec: exec, place: hostBinaryPath, open: open, phase: "idle"}
}

func (h *hostInstall) status() hostInstallStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.view()
}

func (h *hostInstall) view() hostInstallStatus {
	return hostInstallStatus{Phase: h.phase, UserCode: h.code, Error: h.problem}
}

// start begins an install, or a start of a host that is already enrolled. A job that is
// already running is left to finish; its status is the answer.
func (h *hostInstall) start(kind string) hostInstallStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.phase == "downloading" || h.phase == "approval" || h.phase == "installing" {
		return h.view()
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.gen++
	h.stop = cancel
	h.phase = "downloading"
	h.code, h.link, h.problem = "", "", ""
	go h.run(ctx, h.gen, kind)
	return h.view()
}

// cancel stops a download or an enrol that is still waiting. Once install has started, the
// service is being written and is left to finish.
func (h *hostInstall) cancel() hostInstallStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.phase == "downloading" || h.phase == "approval" {
		h.phase = "idle"
		h.code, h.link, h.problem = "", "", ""
		if h.stop != nil {
			h.stop()
		}
	}
	return h.view()
}

// openBrowser opens the verification page enrol printed. It is the page the app read, checked
// to be https, not an address from the window.
func (h *hostInstall) openBrowser() error {
	h.mu.Lock()
	link, phase := h.link, h.phase
	h.mu.Unlock()
	if phase != "approval" || link == "" {
		return errors.New("the sign-in page is not ready yet")
	}
	if h.open == nil {
		return errors.New("the browser could not be opened")
	}
	return h.open(link)
}

func (h *hostInstall) run(ctx context.Context, gen int, kind string) {
	var err error
	defer func() { h.finish(gen, err) }()

	dest, err := h.place()
	if err != nil {
		return
	}
	needFetch := kind == "install"
	if !needFetch {
		if _, statErr := os.Stat(dest); statErr != nil {
			needFetch = true
		}
	}
	if needFetch {
		if err = h.fetch(ctx, dest); err != nil {
			return
		}
	}
	if !h.live(gen) {
		err = nil
		return
	}
	if kind == "install" {
		err = h.exec(ctx, dest, []string{"enrol", "--control-plane", h.origin}, []string{"OUTPOST_INSTALLER=1"}, func(line string) {
			h.noteEnrol(gen, line)
		})
		if err != nil || !h.live(gen) {
			if !h.live(gen) {
				err = nil
			}
			return
		}
	}
	if !h.setPhase(gen, "installing") {
		err = nil
		return
	}
	err = h.exec(ctx, dest, []string{"install"}, []string{"OUTPOST_CONTROL_PLANE=" + h.origin}, nil)
}

func (h *hostInstall) noteEnrol(gen int, line string) {
	text := strings.TrimSpace(line)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gen != gen || h.phase == "idle" {
		return
	}
	if h.link == "" {
		if link, ok := cleanHTTPS(text); ok {
			h.link = link
		}
	}
	if userCode.MatchString(text) {
		h.code = text
	}
	if h.link != "" && h.code != "" && h.phase == "downloading" {
		h.phase = "approval"
	}
}

func (h *hostInstall) live(gen int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gen == gen && h.phase != "idle"
}

func (h *hostInstall) setPhase(gen int, phase string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gen != gen || h.phase == "idle" {
		return false
	}
	h.phase = phase
	return true
}

func (h *hostInstall) finish(gen int, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gen != gen || h.phase == "idle" {
		return
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		h.phase = "error"
		h.problem = oneLine(err.Error())
		return
	}
	h.phase = "ready"
	h.problem = ""
	h.code = ""
}

func oneLine(msg string) string {
	msg = strings.Join(strings.Fields(msg), " ")
	if msg == "" {
		return "The host could not be installed."
	}
	if len(msg) > 240 {
		msg = msg[:240]
	}
	return msg
}

// cleanHTTPS keeps an https URL enrol printed and writes it out again so a command line cannot
// be split on it. Anything else is refused.
func cleanHTTPS(raw string) (string, bool) {
	if raw == "" || strings.ContainsAny(raw, " \t\r\n\"'<>\\") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Opaque != "" {
		return "", false
	}
	out := "https://" + strings.ToLower(u.Host) + escapeRest(u.EscapedPath())
	if u.RawQuery != "" {
		out += "?" + escapeRest(u.RawQuery)
	}
	if u.EscapedFragment() != "" {
		out += "#" + escapeRest(u.EscapedFragment())
	}
	return out, true
}

// hostBinaryPath is where the install scripts put the agent: the user's own bin on macOS and
// Linux, and their own programs directory on Windows.
func hostBinaryPath() (string, error) {
	if runtime.GOOS == "windows" {
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			local = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(local, "Programs", "outpost-host", "outpost-host.exe"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "bin", "outpost-host"), nil
}

func hostDownloadName() (string, error) {
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
	default:
		return "", fmt.Errorf("Outpost runs on macOS, Linux and Windows. This looks like %s.", runtime.GOOS)
	}
	switch runtime.GOARCH {
	case "amd64", "arm64":
	default:
		return "", fmt.Errorf("Outpost does not run on %s yet.", runtime.GOARCH)
	}
	name := "outpost-host-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name, nil
}

// downloadHostBinary fetches the host from the app's own server and refuses a redirect that
// leaves it, an answer that is not a program, and an answer larger than a host agent.
func downloadHostBinary(ctx context.Context, upstream *url.URL, rawURL, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	client := &http.Client{
		Timeout: 2 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || req.URL.Scheme != upstream.Scheme || !strings.EqualFold(req.URL.Host, upstream.Host) {
				return errors.New("the download left the Outpost server")
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the Outpost server answered %d for the host", res.StatusCode)
	}
	var head [4]byte
	if _, err := io.ReadFull(res.Body, head[:]); err != nil || !looksLikeHost(head[:]) {
		return errors.New("the download was not an Outpost host")
	}
	tmp := dest + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		f.Close()
		if !renamed {
			os.Remove(tmp)
		}
	}()
	if _, err := f.Write(head[:]); err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(res.Body, maxHostBytes+1))
	if err != nil {
		return err
	}
	if n > maxHostBytes {
		return errors.New("the download is larger than a host agent")
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return err
	}
	renamed = true
	return os.Chmod(dest, 0o755)
}

func looksLikeHost(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	if bytes.HasPrefix(b, []byte{0x7f, 'E', 'L', 'F'}) || bytes.HasPrefix(b, []byte{'M', 'Z'}) {
		return true
	}
	for _, m := range [][]byte{
		{0xfe, 0xed, 0xfa, 0xce},
		{0xfe, 0xed, 0xfa, 0xcf},
		{0xce, 0xfa, 0xed, 0xfe},
		{0xcf, 0xfa, 0xed, 0xfe},
		{0xca, 0xfe, 0xba, 0xbe},
		{0xbe, 0xba, 0xfe, 0xca},
	} {
		if bytes.HasPrefix(b, m) {
			return true
		}
	}
	return false
}

func (s *server) fetchHostBinary(ctx context.Context, dest string) error {
	name, err := hostDownloadName()
	if err != nil {
		return err
	}
	return downloadHostBinary(ctx, s.upstream, s.upstream.JoinPath("download", name).String(), dest)
}

func runHostCommand(ctx context.Context, bin string, args []string, extra []string, onLine func(string)) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(os.Environ(), extra...)
	var last string
	lw := &lineWriter{on: func(line string) {
		last = line
		if onLine != nil {
			onLine(line)
		}
	}}
	cmd.Stdout = lw
	cmd.Stderr = lw
	err := cmd.Run()
	lw.flush()
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	if last != "" {
		return errors.New(last)
	}
	return err
}

// lineWriter calls on with each line. stdout and stderr share it, so writes are serialised.
type lineWriter struct {
	mu   sync.Mutex
	rest string
	on   func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rest += string(p)
	if len(w.rest) > 8192 && !strings.Contains(w.rest, "\n") {
		w.rest = w.rest[len(w.rest)-1024:]
	}
	w.drain()
	return len(p), nil
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if strings.TrimSpace(w.rest) != "" {
		w.on(strings.TrimRight(w.rest, "\r"))
	}
	w.rest = ""
}

func (w *lineWriter) drain() {
	for {
		i := strings.IndexByte(w.rest, '\n')
		if i < 0 {
			return
		}
		line := strings.TrimRight(w.rest[:i], "\r")
		w.rest = w.rest[i+1:]
		if strings.TrimSpace(line) != "" {
			w.on(line)
		}
	}
}
