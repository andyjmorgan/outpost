package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

func (s *Server) activeAccount(w http.ResponseWriter, r *http.Request, owner string) bool {
	deleted, err := s.Devices.RevokedOwners(r.Context(), []string{owner})
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return false
	}
	if len(deleted) != 0 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

var (
	errGitHubRevoke    = errors.New("GitHub grant revocation failed")
	errGitHubSetup     = errors.New("GitHub app credentials are required to revoke the saved grant")
	errGitHubReconnect = errors.New("Reconnect GitHub in Preferences so Outpost can revoke its grant, then retry deletion.")
)

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	// Authenticate the caller even on retries, when all other account routes are closed.
	owner, err := s.Auth.ClientToken(r.Context(), bearer(r))
	if err != nil || s.Auth.Public().Dev || !validAdminSegment(owner) {
		http.Error(w, "a signed-in account is required", http.StatusUnauthorized)
		return
	}
	if s.Keycloak == nil {
		http.Error(w, "Account deletion needs OUTPOST_KEYCLOAK_ADMIN_CLIENT_ID and OUTPOST_KEYCLOAK_ADMIN_CLIENT_SECRET for a Keycloak service account with permission to delete realm users.", http.StatusServiceUnavailable)
		return
	}
	// A browser may go away after confirming. Finish both local cleanup and identity
	// deletion under a bounded deadline, so losing the response only costs a retry.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 28*time.Second)
	defer cancel()
	token, err := s.Keycloak.accessToken(ctx)
	if err != nil {
		s.logf("account deletion: %v", err)
		http.Error(w, "Could not authenticate the Keycloak admin service account.", http.StatusBadGateway)
		return
	}
	// GitHub App access tokens expire. Refresh first under the existing rotation lock
	// so a temporary revocation failure still leaves the new credentials available.
	if s.GitHub != nil && s.githubStore() != nil {
		if _, err := s.usableGitHubAccount(ctx, owner); err != nil {
			s.logf("account deletion: reading GitHub credentials: %v", err)
			http.Error(w, "Could not prepare the GitHub connection for deletion.", http.StatusBadGateway)
			return
		}
	}
	lifetime := s.AccessTokenLifetime
	if lifetime == 0 {
		lifetime = 24 * time.Hour
	}
	deadline, _ := ctx.Deadline()
	err = s.Devices.DeleteAccount(ctx, owner, deadline.Add(max(lifetime, githubStateTTL)), func(a *GitHubAccount) error {
		if s.GitHub == nil {
			return errGitHubSetup
		}
		if a.Token == "" {
			return errGitHubReconnect
		}
		if err := s.GitHub.revoke(ctx, a.Token); err != nil {
			return fmt.Errorf("%w: %w", errGitHubRevoke, err)
		}
		return nil
	})
	switch {
	case errors.Is(err, errGitHubSetup):
		http.Error(w, errGitHubSetup.Error(), http.StatusServiceUnavailable)
	case errors.Is(err, errGitHubReconnect):
		http.Error(w, errGitHubReconnect.Error(), http.StatusConflict)
	case errors.Is(err, errGitHubRevoke):
		s.logf("account deletion: %v", err)
		http.Error(w, "Could not revoke the GitHub grant. Please retry.", http.StatusBadGateway)
	case err != nil:
		s.logf("account deletion: %v", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
	default:
		s.closeAccountSockets(owner)
		if err := s.Keycloak.deleteUser(ctx, token, owner); err != nil {
			s.logf("account deletion: %v", err)
			http.Error(w, "Outpost data was removed. Keycloak account deletion failed. Check the service account's permission to delete users and retry.", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// Machine revocation ends its clients' channels and mesh channels. A client's socket can also
// be open before its first machine or after its last, so close it by owner.
func (s *Server) closeAccountSockets(owner string) {
	s.mu.Lock()
	var hosts []*hostConn
	for _, h := range s.hosts {
		if h.owner == owner {
			hosts = append(hosts, h)
		}
	}
	for m := range s.muxes {
		if m.owner == owner {
			m.cancel()
		}
	}
	s.mu.Unlock()
	for _, h := range hosts {
		s.revoke(h)
	}
}
