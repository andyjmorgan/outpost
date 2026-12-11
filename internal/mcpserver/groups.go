package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/mcptools"
)

// The group tools use the web app's groups API (docs/contract.md, section 10b) with the
// caller's own token. The server checks the account's MCP setting again: reading needs Allow
// MCP, writing Allow steering too.

func (b backend) GroupsList(ctx context.Context, c mcptools.Caller) (wire.GroupsListResult, error) {
	var out wire.GroupsListResult
	err := b.groups(ctx, c, http.MethodGet, "/api/v1/groups", nil, &out)
	return out, err
}

func (b backend) GroupCreate(ctx context.Context, c mcptools.Caller, requestKey, name string) (wire.ActivityGroup, error) {
	var out wire.ActivityGroup
	err := b.groups(ctx, c, http.MethodPost, "/api/v1/groups", wire.GroupsCreateParams{RequestKey: requestKey, Name: name}, &out)
	return out, err
}

func (b backend) GroupRename(ctx context.Context, c mcptools.Caller, id, name, revision string) (wire.ActivityGroup, error) {
	var out wire.ActivityGroup
	err := b.groups(ctx, c, http.MethodPatch, "/api/v1/groups/"+url.PathEscape(id), map[string]string{"name": name, "revision": revision}, &out)
	return out, err
}

func (b backend) GroupMember(ctx context.Context, c mcptools.Caller, hostID, sessionID, groupID string) error {
	path := "/api/v1/groups/members/" + url.PathEscape(hostID) + "/" + url.PathEscape(sessionID)
	if groupID == "" {
		return b.groups(ctx, c, http.MethodDelete, path, nil, nil)
	}
	return b.groups(ctx, c, http.MethodPut, path, map[string]string{"groupId": groupID}, nil)
}

// groups makes one call to the groups API and reads its answer into out.
func (b backend) groups(ctx context.Context, c mcptools.Caller, method, path string, body, out any) error {
	s, u := b.s, c.(user)
	var in io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		in = bytes.NewReader(raw)
	}
	r, err := http.NewRequestWithContext(ctx, method, s.cfg.Outpost+path, in)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+u.Token)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.http.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent:
		if out == nil {
			return nil
		}
		return json.Unmarshal(raw, out)
	case http.StatusForbidden:
		// The server checks the setting too: it changed since this call began.
		if method == http.MethodGet {
			return mcptools.ErrMCPOff
		}
		return mcptools.ErrReadOnly
	case http.StatusConflict:
		var current wire.ActivityGroup
		if json.Unmarshal(raw, &current) != nil {
			return &mcptools.GroupError{Status: resp.StatusCode, Message: "the group has changed"}
		}
		return &mcptools.GroupError{Status: resp.StatusCode, Message: "the group has changed", Current: &current}
	case http.StatusNotFound, http.StatusUnprocessableEntity:
		return &mcptools.GroupError{Status: resp.StatusCode, Message: strings.TrimSpace(string(raw))}
	}
	return fmt.Errorf("outpost answered %d to a groups call", resp.StatusCode)
}
