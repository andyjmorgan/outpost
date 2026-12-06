package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/andyjmorgan/outpost/internal/mcptools"
)

// Discovery uses the web console's authenticated endpoints. The GitHub token stays with
// the control plane; only the host requests it when preparing a session's checkout.
func (b backend) GitHubGet(ctx context.Context, c mcptools.Caller, path string, out any) error {
	s, u := b.s, c.(user)
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.Outpost+path, nil)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+u.Token)
	resp, err := s.http.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		switch resp.StatusCode {
		case http.StatusConflict:
			return mcptools.Linked(mcptools.AnchorIntegrations, errors.New("Connect GitHub in Outpost Preferences → Integrations, then try again."))
		case http.StatusForbidden:
			// The server checks the setting too: it was turned off since this call began.
			return mcptools.ErrMCPOff
		}
		return fmt.Errorf("outpost answered %d listing GitHub repositories or branches", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(out)
}
