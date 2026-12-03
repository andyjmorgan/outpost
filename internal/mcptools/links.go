package mcptools

import (
	"errors"
	"fmt"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Where on the web app's Preferences page each setting a tool can be refused for lives: the
// sections carry these ids, so a refusal links straight to the switch that would allow it.
const (
	AnchorMCP          = "outpost-mcp"
	AnchorFullAccess   = "full-access"
	AnchorDevices      = "device-security"
	AnchorIntegrations = "integrations"
)

// SiblingRefusal marks a machine's refusal of another machine's call for want of a level: the
// level is set under Preferences → Device security.
const SiblingRefusal = "Preferences → Device security"

// linked is a refusal the user can lift in Preferences, at anchor.
type linked struct {
	error
	anchor string
}

func (l linked) Unwrap() error { return l.error }

// Linked marks err as lifted by the setting at anchor on Preferences.
func Linked(anchor string, err error) error { return linked{err, anchor} }

// SettingsURL is the web app's Preferences, at anchor.
func (s *Tools) SettingsURL(anchor string) string {
	return strings.TrimRight(s.WebURL, "/") + "/preferences#" + anchor
}

// withLink adds, to a refusal the user can lift, a link to the setting that would lift it.
func (s *Tools) withLink(err error) error {
	if err == nil || s.WebURL == "" {
		return err
	}
	var l linked
	var rpcErr *wire.Error
	anchor := ""
	switch {
	case errors.As(err, &l):
		anchor = l.anchor
	case errors.Is(err, ErrMCPOff), errors.Is(err, ErrReadOnly):
		anchor = AnchorMCP
	case errors.Is(err, ErrNoFullAccess):
		anchor = AnchorFullAccess
	case errors.As(err, &rpcErr) && rpcErr.Code == peer.CodeForbidden && strings.Contains(rpcErr.Message, SiblingRefusal),
		strings.Contains(err.Error(), SiblingRefusal): // the other machine's refusal, however it was wrapped
		anchor = AnchorDevices
	}
	if anchor == "" {
		return err
	}
	return fmt.Errorf("%w Change it here: %s", err, s.SettingsURL(anchor))
}
