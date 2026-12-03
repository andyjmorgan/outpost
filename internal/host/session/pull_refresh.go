package session

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

type pullKey struct {
	repo   string
	number int64
}

type pullCheck struct {
	next time.Time
	// A new local observation can make a still-cached GitHub result out of date.
	verified *wire.SessionPullRequest
}

func readGitHubPull(ctx context.Context, client *http.Client, token string, key pullKey) (wire.SessionPullRequest, time.Time, error) {
	var pr wire.SessionPullRequest
	if !gitops.ValidGitHubRepo(key.repo) || key.number < 1 {
		return pr, time.Time{}, fmt.Errorf("invalid pull request")
	}
	url := fmt.Sprintf("https://api.github.com/repos/%s/pulls/%d", key.repo, key.number)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return pr, time.Time{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return pr, time.Time{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var retry time.Time
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusTooManyRequests ||
			(resp.StatusCode == http.StatusForbidden && (resp.Header.Get("Retry-After") != "" || resp.Header.Get("X-RateLimit-Remaining") == "0")) {
			retry = time.Now().Add(time.Minute)
			if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
				retry = time.Now().Add(time.Duration(seconds) * time.Second)
			}
			if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && resp.Header.Get("X-RateLimit-Remaining") == "0" && time.Unix(reset, 0).After(retry) {
				retry = time.Unix(reset, 0)
			}
		}
		return pr, retry, fmt.Errorf("GitHub returned status %d", resp.StatusCode)
	}
	var response struct {
		Number int64  `json:"number"`
		Title  string `json:"title"`
		State  string `json:"state"`
		Merged bool   `json:"merged"`
		Draft  bool   `json:"draft"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&response); err != nil {
		return pr, time.Time{}, err
	}
	if response.Number != key.number || (response.State != "open" && response.State != "closed") {
		return pr, time.Time{}, fmt.Errorf("unexpected GitHub pull request")
	}
	state := wire.PullRequestStateOpen
	switch {
	case response.Merged:
		state = wire.PullRequestStateMerged
	case response.State == "closed":
		state = wire.PullRequestStateClosed
	case response.Draft:
		state = wire.PullRequestStateDraft
	}
	return wire.SessionPullRequest{Repo: key.repo, Number: key.number, Title: response.Title, State: state}, time.Time{}, nil
}

// RefreshPullRequests reads linked PRs directly from GitHub using the connected account.
// A host with no PRs never asks for credentials. The caller cancels and joins this worker
// before closing the session store.
func (s *Service) RefreshPullRequests(ctx context.Context, token func(context.Context) (string, error)) {
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || req.URL.Host != "api.github.com" || len(via) >= 5 {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	checks := map[pullKey]pullCheck{}
	var pause time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.pullRefresh:
		}
		if time.Now().Before(pause) {
			continue
		}
		pause = s.refreshPulls(ctx, client, token, checks)
	}
}

func (s *Service) refreshPulls(ctx context.Context, client *http.Client, token func(context.Context) (string, error), checks map[pullKey]pullCheck) time.Time {
	sessions, err := queryPayloads[Session](ctx, s.store.db, `SELECT payload FROM sessions WHERE json_array_length(payload,'$.pullRequests') > 0`)
	if err != nil {
		return time.Time{}
	}
	type observation struct {
		sessionID string
		previous  wire.SessionPullRequest
	}
	observations := map[pullKey][]observation{}
	pending := map[pullKey]bool{}
	now := time.Now()
	for _, sess := range sessions {
		for _, pr := range sess.PullRequests {
			key := pullKey{strings.ToLower(pr.Repo), pr.Number}
			observations[key] = append(observations[key], observation{sess.ID, pr})
			check := checks[key]
			if !check.next.After(now) || (check.verified != nil && (pr.State != check.verified.State || pr.Title != check.verified.Title)) {
				pending[key] = true
			}
		}
	}
	for key := range checks {
		if len(observations[key]) == 0 {
			delete(checks, key)
		}
	}
	if len(pending) == 0 {
		return time.Time{}
	}
	bearer, err := token(ctx)
	if err != nil || bearer == "" {
		return now.Add(time.Minute)
	}
	for key := range pending {
		if ctx.Err() != nil {
			break
		}
		pr, retry, err := readGitHubPull(ctx, client, bearer, key)
		if err != nil {
			checks[key] = pullCheck{next: now.Add(5 * time.Minute)}
			if !retry.IsZero() {
				return retry
			}
			continue
		}
		delay := 2 * time.Minute
		switch pr.State {
		case wire.PullRequestStateClosed:
			delay = 15 * time.Minute
		case wire.PullRequestStateMerged:
			delay = 24 * time.Hour
		}
		checks[key] = pullCheck{next: now.Add(delay), verified: &pr}
		for _, ref := range observations[key] {
			if err := s.applyPullRefresh(ctx, ref.sessionID, ref.previous, pr); err != nil && ctx.Err() == nil {
				s.Logf("sessions: saving refreshed pull request: %v", err)
			}
		}
	}
	return time.Time{}
}

func (s *Service) applyPullRefresh(ctx context.Context, id string, previous, fresh wire.SessionPullRequest) error {
	l := s.session(id)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, id)
	if err != nil || sess == nil {
		return err
	}
	index := sess.pullIndex(previous)
	// A local observation arrived while the request was in flight.
	if index < 0 || sess.PullRequests[index] != previous {
		return nil
	}
	fresh.Repo = previous.Repo
	if previous == fresh {
		return nil
	}
	before := sess.repositoryTags()
	sess.PullRequests[index] = fresh
	w := Write{Changes: []any{sess}}
	w.noteRepositoryTags(sess, before)
	_, err = s.commit(ctx, w)
	return err
}
