package openurl

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"time"
)

// Send hands one URL to the agent listening on socket.
func Send(socket string, req Request) error {
	c, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if _, err := c.Write(append(data, '\n')); err != nil {
		return err
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	var reply Reply
	if err := json.Unmarshal(line, &reply); err != nil {
		return errors.New("the agent's answer is not JSON")
	}
	if !reply.OK {
		return errors.New(reply.Error)
	}
	return nil
}

// RunHelper is `outpost-host open-url [--source BROWSER|xdg-open] URL…`, which BROWSER and the
// xdg-open shim run. getenv reads the child's environment. On failure it prints the URL so the
// user can still open it by hand, and returns 1 (a CLI then usually prints it too).
func RunHelper(args []string, getenv func(string) string, stderr io.Writer) int {
	fs := flag.NewFlagSet("open-url", flag.ContinueOnError)
	fs.SetOutput(stderr)
	source := fs.String("source", SourceBrowser, "how the URL arrived: BROWSER or xdg-open")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	urls := fs.Args()
	if len(urls) == 0 {
		fmt.Fprintln(stderr, "usage: outpost-host open-url [--source BROWSER|xdg-open] URL")
		return 2
	}
	socket := getenv(EnvSocket)
	code := 0
	for _, u := range urls {
		req := Request{URL: u, Source: *source, Token: getenv(EnvToken)}
		var err error
		if socket == "" {
			err = errors.New(EnvSocket + " is not set (not started by outpost-host)")
		} else {
			err = Send(socket, req)
		}
		if err != nil {
			fmt.Fprintf(stderr, "outpost-host: could not send the link to your room (%v). Open it yourself:\n  %s\n", err, u)
			code = 1
			continue
		}
		fmt.Fprintln(stderr, "outpost-host: sent the link to your room; open it there.")
	}
	return code
}
