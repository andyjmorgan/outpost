package mcptools

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// A refusal the user can lift in Preferences links to the setting that lifts it; anything else
// is left as it was.
func TestRefusalsLinkToTheSettingThatLiftsThem(t *testing.T) {
	s := &Tools{WebURL: "https://outpost.example/"}
	sibling := wire.Errorf(peer.CodeForbidden, "command:session.start needs steer access for your machine here (it has view): set it in Outpost under %s.", SiblingRefusal)
	for _, c := range []struct {
		err    error
		anchor string
	}{
		{ErrMCPOff, AnchorMCP},
		{ErrReadOnly, AnchorMCP},
		{fmt.Errorf("start: %w", ErrNoFullAccess), AnchorFullAccess},
		{readOnlyOn(relayHost{Name: "box"}), AnchorMCP},
		{noFullAccessOn(relayHost{Name: "box"}), AnchorFullAccess},
		{Linked(AnchorIntegrations, errors.New("Connect GitHub.")), AnchorIntegrations},
		{sibling, AnchorDevices},
		{fmt.Errorf("on box2: %v", sibling), AnchorDevices},
	} {
		got := s.withLink(c.err).Error()
		if !strings.HasSuffix(got, " Change it here: https://outpost.example/preferences#"+c.anchor) {
			t.Errorf("%v: %s", c.err, got)
		}
	}
	for _, err := range []error{errors.New("box is offline"), nil} {
		if got := s.withLink(err); got != err {
			t.Errorf("%v became %v", err, got)
		}
	}
	if !errors.Is(s.withLink(ErrReadOnly), ErrReadOnly) {
		t.Error("the link hides the refusal from errors.Is")
	}
}
