package pi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
)

// Models asks a Pi that keeps no conversation and starts no MCP servers for the models it can
// use. Pi answers a command it has read before it exits at the end of its input.
func (a *Adapter) Models(ctx context.Context) ([]catalog.Model, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd, err := a.command(ctx, []string{"PI_SKIP_VERSION_CHECK=1"}, "--mode", "rpc", "--no-session", "--no-mcp")
	if err != nil {
		return nil, err
	}
	cmd.Dir = os.TempDir()
	cmd.Stdin = strings.NewReader(`{"id":"models","type":"get_available_models"}` + "\n")
	procgroup.Own(cmd)
	procgroup.CancelWith(cmd, procgroup.Kill)
	data, err := cmd.Output()
	if out, perr := models(data); perr == nil || err == nil {
		return out, perr
	}
	return nil, fmt.Errorf("reading Pi models: %w", err)
}

// models reads the answer to get_available_models among Pi's output. Only the picker's fields
// are read: never report provider addresses or headers.
func models(data []byte) ([]catalog.Model, error) {
	scan := bufio.NewScanner(bytes.NewReader(data))
	scan.Buffer(make([]byte, 64<<10), 16<<20)
	for scan.Scan() {
		var r struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			Success bool   `json:"success"`
			Error   string `json:"error"`
			Data    struct {
				Models []model `json:"models"`
			} `json:"data"`
		}
		if json.Unmarshal(scan.Bytes(), &r) != nil || r.Type != "response" || r.ID != "models" {
			continue
		}
		if !r.Success {
			return nil, fmt.Errorf("Pi could not list its models: %s", r.Error)
		}
		var out []catalog.Model
		for _, m := range r.Data.Models {
			id := m.id()
			if id == "" {
				continue
			}
			out = append(out, catalog.Model{ID: id, Label: m.Provider + "/" + m.Name, Efforts: m.efforts()})
		}
		if len(out) == 0 {
			return nil, errors.New("Pi returned no available models")
		}
		return out, nil
	}
	return nil, errors.New("Pi did not list its models")
}

// efforts is the thinking levels Pi accepts for m. A model that reasons takes off to high
// unless its map turns a level off (null); xhigh and max only where the map names them.
func (m *model) efforts() []string {
	if !m.Reasoning {
		return nil
	}
	var out []string
	for _, level := range []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"} {
		raw, mapped := m.Levels[level]
		switch {
		case mapped && string(raw) == "null":
		case level == "xhigh" || level == "max":
			var name string
			if mapped && json.Unmarshal(raw, &name) == nil && name != "" {
				out = append(out, level)
			}
		default:
			out = append(out, level)
		}
	}
	return out
}

func (*Adapter) Usage(context.Context) (catalog.Usage, error) {
	return catalog.Usage{Reason: catalog.ReasonUnsupported}, nil
}
