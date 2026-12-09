package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strconv"

	"github.com/andyjmorgan/outpost/internal/host/procgroup"
)

// Ask starts cmd, shakes hands as a client that can show nothing, asks the agent one thing that
// needs no session, and ends the process. cli is what the program is called, as in Config.
// hello is given the agent's answer to initialize; check then says whether that agent is one to
// ask, and its error is returned in place of asking. The agent's refusal of either request is a
// CallError.
func Ask(ctx context.Context, cli string, cmd *exec.Cmd, hello any, check func() error, method string, result any) error {
	in, out, err := pipes(cmd)
	if err != nil {
		return err
	}
	if err := procgroup.Start(cmd); err != nil {
		in.Close()
		out.Close()
		return err
	}
	// The agent and what it started go when stdin closes; the kill is for one that does not.
	defer func() {
		_ = in.Close()
		_ = procgroup.Kill(cmd.Process.Pid)
		_ = cmd.Wait()
	}()
	lines := scanner(out)
	call := func(id int, method string, params Object, result any) error {
		line, _ := json.Marshal(Object{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if _, err := in.Write(append(line, '\n')); err != nil {
			return err
		}
		for lines.Scan() {
			var f frame
			// What the agent announces or asks before it answers, and anything that is not the
			// protocol, is passed over.
			if json.Unmarshal(lines.Bytes(), &f) != nil || f.Method != "" || string(f.ID) != strconv.Itoa(id) {
				continue
			}
			if f.Error != nil {
				return &CallError{Method: method, RPCError: *f.Error}
			}
			return json.Unmarshal(f.Result, result)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New(cli + " exited before answering " + method)
	}
	if err := call(1, "initialize", initialize(Object{}), hello); err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	return call(2, method, Object{}, result)
}

// initialize is the parameters of the request every connection starts with, as an ACP v1
// client with these capabilities.
func initialize(capabilities Object) Object {
	return Object{"protocolVersion": 1, "clientInfo": Object{"name": "outpost", "version": "1"}, "clientCapabilities": capabilities}
}

// pipes are the two an agent is spoken to over: to its stdin and from its stdout. Call it
// before the process is started.
func pipes(cmd *exec.Cmd) (io.WriteCloser, io.ReadCloser, error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, nil, err
	}
	return in, out, nil
}

// scanner reads an agent's output a line at a time. A line may be as long as a message with
// an image in it.
func scanner(output io.Reader) *bufio.Scanner {
	scan := bufio.NewScanner(output)
	scan.Buffer(make([]byte, 64*1024), 32<<20)
	return scan
}
