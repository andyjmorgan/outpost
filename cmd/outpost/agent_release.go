package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/andyjmorgan/outpost/internal/server"
)

// EnvAgentReleasesURL is where published agent releases are: <url>/<version>/<file>.
const EnvAgentReleasesURL = "OUTPOST_AGENT_RELEASES_URL"

const agentReleaseUsage = `usage: outpost agent-release [show]
       outpost agent-release set <version> [--no-check]    offer every machine this release
       outpost agent-release clear                         go back to the release in the image
       outpost agent-release pin <machine> <version> [--no-check]
                                                           offer one machine (id or name) another release
       outpost agent-release unpin <machine>

Reads OUTPOST_DATABASE_URL, and OUTPOST_AGENT_RELEASES_URL to check a release before offering it:
set and pin refuse a release that can't be fetched, or whose signature or checksums don't check
out, unless --no-check is given. Every server process follows a change within seconds; nothing
restarts. Run it in a server pod: kubectl exec deploy/outpost -- /outpost agent-release show
`

// versionStore is what the command needs from the database.
type versionStore interface {
	server.AgentVersions
	Get(ctx context.Context, id string) (*server.Device, error)
}

// openVersions opens the database (tests replace it).
var openVersions = func(ctx context.Context) (versionStore, func(), error) {
	dsn := os.Getenv("OUTPOST_DATABASE_URL")
	if dsn == "" {
		return nil, nil, errors.New("set OUTPOST_DATABASE_URL to the server's PostgreSQL connection string")
	}
	p, err := server.OpenPostgres(ctx, dsn)
	if err != nil {
		return nil, nil, fmt.Errorf("database: %w", err)
	}
	// Machine names are sealed: finding one by name needs the server's key.
	var sealer *server.Sealer
	if key := os.Getenv("OUTPOST_DATA_KEY"); key != "" {
		if sealer, err = server.NewSealer(key); err != nil {
			p.Close()
			return nil, nil, fmt.Errorf("OUTPOST_DATA_KEY: %w", err)
		}
	}
	p.ReadWith(sealer)
	return p, p.Close, nil
}

// checkRelease fetches and verifies a release (tests replace it).
var checkRelease = func(ctx context.Context, baseURL, version string) (server.AgentRelease, error) {
	return server.CheckRelease(ctx, baseURL, version, nil)
}

func agentReleaseCmd(args []string, stdout, stderr io.Writer) int {
	noCheck := false
	var pos []string
	for _, a := range args {
		switch a {
		case "--no-check", "-no-check":
			noCheck = true
		case "-h", "--help", "help":
			fmt.Fprint(stdout, agentReleaseUsage)
			return 0
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) == 0 {
		pos = []string{"show"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	err := func() error {
		want := map[string]int{"show": 1, "set": 2, "clear": 1, "pin": 3, "unpin": 2}[pos[0]]
		if want == 0 || len(pos) != want {
			return errUsage
		}
		store, closeStore, err := openVersions(ctx)
		if err != nil {
			return err
		}
		defer closeStore()
		check := func(version string) error {
			if noCheck {
				return nil
			}
			base := os.Getenv(EnvAgentReleasesURL)
			if base == "" {
				return fmt.Errorf("%s is not set, so %s can't be checked: set it, or pass --no-check", EnvAgentReleasesURL, version)
			}
			fmt.Fprintf(stdout, "checking %s at %s...\n", version, base)
			rel, err := checkRelease(ctx, base, version)
			if err != nil {
				return fmt.Errorf("refusing %s: %w", version, err)
			}
			fmt.Fprintf(stdout, "%s is signed, and its %d agents match their checksums\n", rel.Version, len(rel.Assets))
			return nil
		}
		switch pos[0] {
		case "show":
			return show(ctx, store, stdout)
		case "set":
			if err := check(pos[1]); err != nil {
				return err
			}
			if err := store.SetAgentTarget(ctx, pos[1]); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "every machine without a pin is now offered %s\n", pos[1])
		case "clear":
			if err := store.SetAgentTarget(ctx, ""); err != nil {
				return err
			}
			fmt.Fprintln(stdout, "no target: the servers offer the release in their image")
		case "pin", "unpin":
			id, err := store.FindDevice(ctx, pos[1])
			if err != nil {
				return err
			}
			version := ""
			if pos[0] == "pin" {
				version = pos[2]
				if err := check(version); err != nil {
					return err
				}
			}
			if err := store.SetAgentPin(ctx, id, version); err != nil {
				return err
			}
			if version == "" {
				fmt.Fprintf(stdout, "%s is offered the default release again\n", id)
			} else {
				fmt.Fprintf(stdout, "%s is now offered %s\n", id, version)
			}
		}
		return nil
	}()
	if errors.Is(err, errUsage) {
		fmt.Fprint(stderr, agentReleaseUsage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "outpost agent-release:", err)
		return 1
	}
	return 0
}

var errUsage = errors.New("usage")

func show(ctx context.Context, store versionStore, w io.Writer) error {
	target, err := store.AgentTarget(ctx)
	if err != nil {
		return err
	}
	if target == "" {
		target = "none (the servers offer the release in their image)"
	}
	fmt.Fprintf(w, "target: %s\n", target)
	pins, err := store.AgentPins(ctx)
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(pins)) {
		name := ""
		if d, err := store.Get(ctx, id); err == nil && d != nil {
			name = d.DisplayName
			if name == "" {
				name = d.Name
			}
		}
		if name != "" && name != id {
			fmt.Fprintf(w, "pin: %s (%s): %s\n", id, name, pins[id])
		} else {
			fmt.Fprintf(w, "pin: %s: %s\n", id, pins[id])
		}
	}
	if base := os.Getenv(EnvAgentReleasesURL); base != "" {
		fmt.Fprintf(w, "releases: %s\n", base)
	}
	return nil
}
