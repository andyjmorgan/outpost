package opencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
)

func (a *Adapter) Models(ctx context.Context) ([]catalog.Model, error) {
	cmd, err := a.command(ctx, "models")
	if err != nil {
		return nil, err
	}
	verbose := legacy(cmd.Env)
	if verbose {
		cmd.Args = append(cmd.Args, "--verbose")
	}
	cmd.Dir = os.TempDir()
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("reading OpenCode models: %w", err)
	}
	if !verbose {
		return modelIDs(data)
	}
	return models(data)
}

// modelIDs reads 2.x's `models`, one provider/model ID a line. It has no names or variants.
func modelIDs(data []byte) ([]catalog.Model, error) {
	var out []catalog.Model
	for line := range strings.Lines(string(data)) {
		id := strings.TrimSpace(line)
		if id == "" {
			continue
		}
		provider, model, ok := strings.Cut(id, "/")
		if !ok || provider == "" || model == "" || strings.ContainsAny(id, " \t{}") {
			return nil, errors.New("OpenCode returned an invalid model catalog")
		}
		out = append(out, catalog.Model{ID: id, Label: id})
	}
	if len(out) == 0 {
		return nil, errors.New("OpenCode returned no available models")
	}
	return out, nil
}

// models --verbose prints an ID line followed by one indented JSON object. Read only the
// public picker fields. In particular, never report or log provider headers and options.
func models(data []byte) ([]catalog.Model, error) {
	scan := bufio.NewScanner(bytes.NewReader(data))
	scan.Buffer(make([]byte, 4096), 4<<20)
	var out []catalog.Model
	for scan.Scan() {
		id := strings.TrimSpace(scan.Text())
		if id == "" {
			continue
		}
		var body bytes.Buffer
		for scan.Scan() {
			body.Write(scan.Bytes())
			body.WriteByte('\n')
			if scan.Text() == "}" {
				break
			}
		}
		var m struct {
			ID, ProviderID, Name string
			Variants             map[string]json.RawMessage
		}
		if json.Unmarshal(body.Bytes(), &m) != nil || m.ID == "" || id != m.ProviderID+"/"+m.ID {
			return nil, errors.New("OpenCode returned an invalid model catalog")
		}
		out = append(out, catalog.Model{ID: id, Label: m.ProviderID + "/" + m.Name, Efforts: slices.Sorted(maps.Keys(m.Variants))})
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("OpenCode returned no available models")
	}
	return out, nil
}

func (*Adapter) Usage(context.Context) (catalog.Usage, error) {
	return catalog.Usage{Reason: catalog.ReasonUnsupported}, nil
}
