// Command devhub is a local control-plane stand-in for driving outpost-host by hand.
//
//	go run ./internal/host/hubtest/cmd/devhub -addr 127.0.0.1:8765
//	outpost-host run --hub ws://127.0.0.1:8765/api/v1/hosts/connect --insecure-no-auth
//
// It prints every message from the agent (stream data decoded and quoted) and reads commands
// from stdin, one per line:
//
//	process.list                                   a call with no params
//	process.spawn {"id":"p1","argv":["ls","-la"]}  a call: method, then params as JSON
//	{"jsonrpc":"2.0","method":"…","id":"x"}        a raw message, sent as is
//	:send 3 echo hi                                text plus a newline on channel 3
//	:eof 3                                         end the hub's side of channel 3
//	:drop                                          drop the socket (the agent reconnects)
//	:close 4409                                    close with a code
//	:help
//
// outpost-host serves its methods only to paired clients over their encrypted channels, never
// on this socket, so it answers a call such as process.list with "method not found". What the
// hub shows is the socket itself: host.hello, the host key, pings, auth and close codes.
package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/hubtest"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

const help = `commands:
  <method> [json params]   call the agent, e.g. files.list {"path":"~"}
  {raw json-rpc}           send a message as is
  :send <channel> <text>   send text and a newline on a channel (stdin, tty)
  :eof <channel>           end the hub's side of a channel
  :drop                    drop the socket; the agent reconnects
  :close <code>            close the socket with a code (4401, 4403, 4409)
  :quiet / :verbose        hide or show stream.data and pings`

var (
	mu      sync.Mutex
	current *hubtest.Host
	quiet   bool
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8765", "listen address")
	flag.Parse()
	hub, err := hubtest.Listen(*addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "devhub:", err)
		os.Exit(1)
	}
	hub.Trace = trace
	fmt.Printf("devhub listening: %s\nrun: outpost-host run --hub %s --insecure-no-auth\n%s\n", hub.URL, hub.URL, help)
	go func() {
		for {
			host, err := hub.Next(context.Background())
			if err != nil {
				return
			}
			mu.Lock()
			current = host
			mu.Unlock()
			fmt.Printf("== agent connected (X-Device-Id %s, Authorization %s)\n", host.Header.Get("X-Device-Id"), redactAuth(host.Header.Get("Authorization")))
			go func(h *hubtest.Host) {
				<-h.Done()
				fmt.Println("== agent disconnected")
			}(host)
		}
	}()
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<20), wire.MessageLimit)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if err := command(line); err != nil {
			fmt.Println("!!", err)
		}
	}
}

func redactAuth(v string) string {
	if v == "" {
		return "none"
	}
	return "Bearer <redacted>"
}

func host() (*hubtest.Host, error) {
	mu.Lock()
	defer mu.Unlock()
	if current == nil {
		return nil, fmt.Errorf("no agent connected")
	}
	return current, nil
}

func command(line string) error {
	if line == ":help" {
		fmt.Println(help)
		return nil
	}
	if line == ":quiet" || line == ":verbose" {
		mu.Lock()
		quiet = line == ":quiet"
		mu.Unlock()
		return nil
	}
	h, err := host()
	if err != nil {
		return err
	}
	switch {
	case strings.HasPrefix(line, "{"):
		var msg wire.Message
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			return err
		}
		return h.SendRaw(&msg)
	case strings.HasPrefix(line, ":send "):
		parts := strings.SplitN(strings.TrimPrefix(line, ":send "), " ", 2)
		id, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			return err
		}
		text := ""
		if len(parts) == 2 {
			text = parts[1]
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return h.Chan(id).Send(ctx, []byte(text+"\n"))
	case strings.HasPrefix(line, ":eof "):
		id, err := strconv.ParseInt(strings.TrimPrefix(line, ":eof "), 10, 64)
		if err != nil {
			return err
		}
		return h.Chan(id).EOF()
	case line == ":drop":
		h.Drop()
		return nil
	case strings.HasPrefix(line, ":close "):
		code, err := strconv.Atoi(strings.TrimPrefix(line, ":close "))
		if err != nil {
			return err
		}
		return h.Close(code, "devhub")
	case strings.HasPrefix(line, ":"):
		return fmt.Errorf("unknown command; :help")
	}
	method, params, _ := strings.Cut(line, " ")
	var p any
	if params = strings.TrimSpace(params); params != "" {
		if err := json.Unmarshal([]byte(params), &p); err != nil {
			return fmt.Errorf("params are not JSON: %w", err)
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if _, err := h.CallRaw(ctx, method, p); err != nil {
			fmt.Println("!!", err)
		}
	}()
	return nil
}

func trace(dir string, msg *wire.Message) {
	mu.Lock()
	q := quiet
	mu.Unlock()
	switch msg.Method {
	case wire.MethodStreamData:
		if q {
			return
		}
		var p wire.StreamDataParams
		if json.Unmarshal(msg.Params, &p) == nil {
			data, _ := base64.StdEncoding.DecodeString(p.Data)
			shown := string(data)
			if len(shown) > 400 {
				shown = shown[:400] + fmt.Sprintf("… (%d bytes)", len(data))
			}
			fmt.Printf("%s stream.data ch=%d off=%d %q\n", dir, p.Channel, p.Offset, shown)
			return
		}
	case wire.MethodStreamAck, wire.MethodHostPing:
		if q {
			return
		}
	case wire.MethodHostAuth:
		fmt.Printf("%s host.auth (token redacted)\n", dir)
		return
	}
	if msg.IsResponse() && q && strings.HasPrefix(msg.IDString(), wire.MethodHostPing+":") {
		return
	}
	data, _ := json.Marshal(msg)
	fmt.Printf("%s %s\n", dir, data)
}
