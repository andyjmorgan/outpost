package pi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

func (rt *runtime) StartTurn(in session.TurnInput) error {
	rt.control.Lock()
	defer rt.control.Unlock()
	images, err := readImages(in.Images)
	if err != nil {
		return err
	}
	rt.mu.Lock()
	busy, exited, config := rt.active || rt.prompting, rt.exited, rt.config
	rt.mu.Unlock()
	switch {
	case exited:
		return rt.gone()
	case busy:
		return errors.New("Pi is running a turn")
	}
	// The client's Compact action, and Pi's own word for it. RPC mode has a command for it and
	// does not read the shortcut in a prompt.
	if command, args, _ := strings.Cut(strings.TrimSpace(in.Text), " "); command == "/compact" && len(images) == 0 {
		rt.compact(strings.TrimSpace(args))
		return nil
	}
	// Choices are applied once the turn before is over, and a failed one sends no prompt.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := rt.apply(ctx, config); err != nil {
		return err
	}
	return rt.prompt(in.Text, images)
}

// apply selects the session's model and thinking level, where they differ from Pi's.
func (rt *runtime) apply(ctx context.Context, c session.Config) error {
	rt.mu.Lock()
	current, effort := rt.model, rt.effort
	rt.mu.Unlock()
	if c.Model != nil && *c.Model != "" && *c.Model != current {
		provider, id, ok := strings.Cut(*c.Model, "/")
		if !ok {
			return fmt.Errorf("Pi model %q does not name its provider", *c.Model)
		}
		var m model
		if err := rt.call(ctx, acp.Object{"type": "set_model", "provider": provider, "modelId": id}, &m); err != nil {
			return err
		}
		rt.mu.Lock()
		rt.model = *c.Model
		rt.mu.Unlock()
	}
	rt.mu.Lock()
	effort = rt.effort
	rt.mu.Unlock()
	if c.Effort != nil && *c.Effort != "" && *c.Effort != effort {
		if err := rt.call(ctx, acp.Object{"type": "set_thinking_level", "level": *c.Effort}, nil); err != nil {
			return err
		}
		rt.mu.Lock()
		rt.effort = *c.Effort
		rt.mu.Unlock()
	}
	return nil
}

// compact has Pi summarise the conversation so far, as a turn of its own. Pi says how it is
// going in its compaction events, and an abort cancels it. The caller holds control.
func (rt *runtime) compact(instructions string) {
	rt.mu.Lock()
	rt.begin()
	rt.mu.Unlock()
	cmd := acp.Object{"type": "compact"}
	if instructions != "" {
		cmd["customInstructions"] = instructions
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		err := rt.call(ctx, cmd, nil)
		rt.mu.Lock()
		defer rt.mu.Unlock()
		if err != nil && !rt.interrupted {
			rt.stop, rt.problem = "error", err.Error()
		}
		rt.end()
	}()
}

// prompt starts a run. The turn opens when Pi takes the prompt, or before that with the run or
// with a question a command asks first. Then prompt returns with the turn open and Pi's answer
// still to come, so that the person's answer can reach Pi. The caller holds control.
func (rt *runtime) prompt(text string, images []acp.Object) error {
	early := make(chan struct{})
	rt.mu.Lock()
	rt.prompting, rt.early = true, early
	before := rt.ended
	rt.mu.Unlock()
	cmd := acp.Object{"type": "prompt", "message": text}
	if len(images) > 0 {
		cmd["images"] = images
	}
	taken := make(chan error, 1)
	go func() { taken <- rt.take(cmd, before) }()
	select {
	case err := <-taken:
		return err
	case <-early:
		return nil
	}
}

// take sends a prompt and reads Pi's answer to it. Pi answers once the prompt is taken, which
// can wait on MCP servers to connect and, when a command asks them something first, on the person.
func (rt *runtime) take(cmd acp.Object, before int) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go rt.patience(ctx, cancel, time.Minute)
	var r struct {
		Disposition string `json:"disposition"`
	}
	err := rt.call(ctx, cmd, &r)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.prompting, rt.early = false, nil
	opened := rt.active && rt.ended == before
	switch {
	case err != nil && opened:
		// The turn opened for a question: it ends with why the prompt went no further.
		if !rt.interrupted {
			rt.stop, rt.problem = "error", refusal(err).Error()
		}
		rt.end()
		return nil
	case err != nil:
		rt.held = nil
		return refusal(err)
	case rt.ended != before:
		// The reader got through the whole run first: the turn has been and gone.
		return nil
	case !opened:
		rt.begin()
	}
	switch {
	case r.Disposition == "handled" && !rt.running:
		// An extension command or input handler took it: there is no run, unless one it
		// started has already begun.
		rt.end()
	case rt.interrupted:
		// Stopped while Pi was still taking the prompt: the abort sent then found no run.
		_ = rt.write(acp.Object{"type": "abort", "id": fmt.Sprintf("o%d", rt.seq.Add(1))})
	}
	return nil
}

// patience gives up on a command after limit, unless Pi is waiting on the person.
func (rt *runtime) patience(ctx context.Context, cancel context.CancelFunc, limit time.Duration) {
	t := time.NewTicker(limit)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			rt.mu.Lock()
			waiting := len(rt.requests) > 0
			rt.mu.Unlock()
			if !waiting {
				cancel()
				return
			}
		}
	}
}

// refusal is Pi's refusal of a prompt, without the pointers to its docs it adds.
func refusal(err error) error {
	msg, _, _ := strings.Cut(err.Error(), "\n\n")
	return errors.New(msg)
}

func (rt *runtime) begin() {
	held := rt.held
	rt.turn = turn{active: true, prompting: rt.prompting, running: rt.running, ended: rt.ended, steers: rt.steers, missed: rt.missed,
		clearing: rt.clearing, tools: map[string]*tool{}, blocks: map[int]*text{}}
	rt.out.Send(session.AdapterEvent{Kind: session.EventTurnStarted})
	if rt.fresh {
		rt.fresh = false
		rt.notice("Pi had not saved this conversation, so it starts again from here.", "warning")
	}
	for _, e := range held {
		rt.out.Send(e)
	}
}

func (rt *runtime) Steer(in session.TurnInput) error {
	rt.control.Lock()
	defer rt.control.Unlock()
	images, err := readImages(in.Images)
	if err != nil {
		return err
	}
	st := steer{id: in.MessageID, text: in.Text, images: images}
	rt.mu.Lock()
	// Pi queues a steer it gets while idle for whatever prompt comes next, so one is only
	// sent into a run that is going on, and is the one the service chose.
	if !rt.active || !rt.running || rt.settling || rt.interrupted || in.TurnsEnded != rt.ended {
		rt.mu.Unlock()
		return &session.TurnEndedError{Reason: "Pi turn is over"}
	}
	// Noted before it is sent: Pi lists its queue before it answers.
	rt.steers = append(rt.steers, st)
	rt.mu.Unlock()
	cmd := acp.Object{"type": "steer", "message": in.Text}
	if len(images) > 0 {
		cmd["images"] = images
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var r struct {
		Disposition string `json:"disposition"`
	}
	err = rt.call(ctx, cmd, &r)
	if err != nil || r.Disposition == "handled" {
		rt.mu.Lock()
		rt.forget(st.id)
		rt.mu.Unlock()
	}
	return err
}

func (rt *runtime) forget(id string) {
	for i, s := range rt.steers {
		if s.id == id {
			rt.steers = append(rt.steers[:i:i], rt.steers[i+1:]...)
			return
		}
	}
}

// Interrupt takes back the steers Pi has not read, answers what it is waiting on, and aborts
// the run. The order matters: a call that is refused lets the run go on to read its queue, Pi
// does not answer an abort while a dialog is open, and it appends a steer still queued at an
// abort to the conversation unanswered.
func (rt *runtime) Interrupt() error {
	rt.control.Lock()
	defer rt.control.Unlock()
	rt.mu.Lock()
	if !rt.active || rt.interrupted {
		rt.mu.Unlock()
		return nil
	}
	rt.interrupted = true
	rt.mu.Unlock()
	rt.takeBack()
	rt.mu.Lock()
	rt.cancelRequests("The user stopped the turn.")
	rt.mu.Unlock()
	return rt.write(acp.Object{"type": "abort", "id": fmt.Sprintf("o%d", rt.seq.Add(1))})
}

// takeBack empties Pi's queue of steers. The ones it gives back were never read, and are
// answered next, in a turn of their own; Pi takes steers in the order they came, so any others
// it had already read. The caller holds control, so no steer is on its way.
func (rt *runtime) takeBack() {
	rt.mu.Lock()
	if len(rt.steers) == 0 {
		rt.mu.Unlock()
		return
	}
	rt.clearing = true
	rt.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var cleared struct {
		Steering []string `json:"steering"`
	}
	err := rt.call(ctx, acp.Object{"type": "clear_queue"}, &cleared)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.clearing = false
	if err == nil {
		unread := min(len(cleared.Steering), len(rt.steers))
		rt.missed = append(rt.missed, rt.steers[len(rt.steers)-unread:]...)
		rt.steers = nil
	}
}

// settled is agent_settled: Pi will do nothing more by itself. A steer that reached Pi after
// its last step waits in its queue for whatever prompt comes next: it is taken back first.
func (rt *runtime) settled(aborted bool) {
	rt.running = false
	rt.aborted = rt.aborted || aborted
	if !rt.active {
		return
	}
	if len(rt.steers) == 0 {
		rt.end()
		if missed := rt.missed; len(missed) > 0 {
			// The prompt is sent from elsewhere: its answer is read here.
			rt.missed = nil
			go func() {
				rt.control.Lock()
				defer rt.control.Unlock()
				rt.answer(missed)
			}()
		}
		return
	}
	rt.settling = true
	go func() {
		rt.control.Lock()
		defer rt.control.Unlock()
		rt.takeBack()
		rt.mu.Lock()
		rt.end()
		missed := rt.missed
		rt.missed = nil
		rt.mu.Unlock()
		rt.answer(missed)
	}()
}

// end reports the turn over. Messages that were steered into it and never read are named in
// Steered: the caller sends them as the next prompt.
func (rt *runtime) end() {
	if !rt.active {
		return
	}
	rt.finishText()
	rt.cancelRequests("The turn is over.")
	status, failure := session.TurnCompleted, (*session.Failure)(nil)
	switch {
	case rt.interrupted || rt.aborted || rt.stop == "aborted":
		status = session.TurnInterrupted
	case rt.stop == "error":
		status, failure = session.TurnFailed, classify(rt.problem)
	}
	rt.closeTools(status)
	rt.closeNotices(status)
	e := session.AdapterEvent{Kind: session.EventTurnEnded, Status: status, Failure: failure}
	if rt.counted {
		usage := rt.usage
		e.Usage = &usage
	}
	for _, s := range rt.missed {
		e.Steered = append(e.Steered, s.id)
	}
	rt.out.Send(e)
	rt.active, rt.settling = false, false
	rt.ended++
	go rt.refresh(true)
}

// answer sends messages Pi never read as a turn of their own, the one the service was told
// to expect. The caller holds control.
func (rt *runtime) answer(missed []steer) {
	if len(missed) == 0 {
		return
	}
	var texts []string
	var images []acp.Object
	for _, s := range missed {
		texts = append(texts, s.text)
		images = append(images, s.images...)
	}
	err := rt.prompt(strings.Join(texts, "\n\n"), images)
	if err == nil {
		return
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.active {
		rt.begin()
		rt.stop, rt.problem = "error", err.Error()
		rt.end()
	}
}

// classify sorts a failed turn by what Pi's provider said.
func classify(msg string) *session.Failure {
	lower := strings.ToLower(msg)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(lower, w) {
				return true
			}
		}
		return false
	}
	class := "provider"
	switch {
	case has("usage limit", "rate limit", "quota", "limit reached", "insufficient_quota", "billing"):
		class = "usage_limit"
	case has("unauthorized", "forbidden", "api key", "authentication", "401", "403", "/login"):
		class = "permission"
	case has("connection error", "econnrefused", "econnreset", "etimedout", "enotfound", "fetch failed", "network", "socket hang up", "timed out"):
		class = "transport"
	}
	if msg == "" {
		msg = "Pi could not finish the turn."
	}
	return &session.Failure{Class: class, Message: msg}
}

// maxImageBytes is the most the images of one message may add up to.
const maxImageBytes = 32 << 20

// readImages reads the files a message names as Pi's image content. Each must be a regular
// file of a kind models take, and together they must fit maxImageBytes.
func readImages(paths []string) ([]acp.Object, error) {
	var blocks []acp.Object
	remaining := int64(maxImageBytes)
	for _, path := range paths {
		data, err := readImage(path, remaining)
		if err != nil {
			return nil, err
		}
		mime := http.DetectContentType(data)
		switch mime {
		case "image/jpeg", "image/png", "image/webp", "image/gif":
		default:
			return nil, fmt.Errorf("cannot attach %q: it is not a JPEG, PNG, WebP or GIF image (%s)", path, mime)
		}
		remaining -= int64(len(data))
		blocks = append(blocks, acp.Object{"type": "image", "data": base64.StdEncoding.EncodeToString(data), "mimeType": mime})
	}
	return blocks, nil
}

func readImage(path string, limit int64) ([]byte, error) {
	// Not blocking: opening a pipe nobody writes to would otherwise wait for good.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("reading an attached image: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("reading an attached image: %w", err)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("cannot attach %q: it is not a regular file", path)
	}
	tooBig := errors.New("image attachments exceed 32 MiB")
	if st.Size() > limit {
		return nil, tooBig
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("reading an attached image: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, tooBig
	}
	return data, nil
}
