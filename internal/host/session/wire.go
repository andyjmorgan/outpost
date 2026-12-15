package session

import "github.com/andyjmorgan/outpost/internal/host/wire"

// The session contract is served with the generated wire types (wire/host.openrpc.json). The
// types in this package stay the record: the store keeps them as JSON, and an event carries the
// entity as it was stored. Each converts to its wire type field by field, writing the same JSON;
// wire_test.go holds them to that.

// Wire is the session as the contract sends it.
func (s *Session) Wire() wire.Session {
	return wire.Session{
		Preparation: s.Preparation.wire(), ID: s.ID, Agent: s.Agent.wire(), Harness: wire.Harness(s.Harness), Profile: wire.Opt(s.Profile), NativeID: s.NativeID,
		Title: s.Title, TitleBy: wire.Opt(s.TitleBy), Cwd: s.Cwd, Git: s.Git.wire(), Repositories: s.Repositories, PullRequests: s.PullRequests, Model: s.Model, Effort: s.Effort,
		Mode: wire.SessionMode(s.Mode), Plan: s.Plan, Status: wire.SessionStatus(s.Status), ActiveTurnID: s.ActiveTurnID, PendingRequest: s.PendingRequest.wire(),
		BackgroundTasks: wire.Each(s.BackgroundTasks, BackgroundTask.wire), RecentTasks: wire.Each(s.RecentTasks, BackgroundTask.wire), LastError: s.LastError.wire(),
		ContextUsage: s.ContextUsage.wire(), External: s.External, CreatedAt: wire.Time(s.CreatedAt),
		UpdatedAt: wire.Time(s.UpdatedAt), ArchivedAt: wire.TimePtr(s.ArchivedAt), ReloadedAt: wire.TimePtr(s.ReloadedAt), ForkedFrom: s.ForkedFrom.wire(),
		Reminder: s.Reminder.wire(), OwnedWorktree: s.OwnedWorktree,
		Unread: wire.Opt(s.Unread), UnreadSeq: wire.Opt(s.UnreadSeq), UnreadAt: wire.TimePtr(s.UnreadAt), LastMessagePreview: wire.Opt(s.LastMessagePreview),
	}
}

func (p *Preparation) wire() *wire.SessionPreparation {
	if p == nil {
		return nil
	}
	return &wire.SessionPreparation{
		Phase: wire.PreparationPhase(p.Phase), Operation: wire.Opt(p.Operation), Done: wire.Opt(p.Done), Total: wire.Opt(p.Total),
		Commit: wire.Opt(p.Commit), Key: p.Key, Attempt: p.Attempt, Branch: p.Branch, From: p.From,
		StartedAt: wire.Time(p.StartedAt), ReportedAt: wire.Time(p.ReportedAt), Error: wire.Opt(p.Error),
		FetchFailed: wire.Opt(p.FetchFailed), Github: wire.Opt(p.GitHub),
	}
}

func (a *AgentProfile) wire() *wire.SessionAgent {
	if a == nil {
		return nil
	}
	return &wire.SessionAgent{Job: a.Job, IconURL: a.IconURL, IconColor: wire.Opt(a.IconColor), FavoritedAt: wire.TimePtr(a.FavoritedAt), HistoryThrough: wire.Opt(int64(a.HistoryThrough)), PendingTimers: wire.Opt(a.PendingTimers), FavoriteCleared: wire.Opt(a.FavoriteCleared), Revision: a.Revision}
}

func (g *Git) wire() *wire.SessionGit {
	if g == nil {
		return nil
	}
	return &wire.SessionGit{Repo: g.Repo, Branch: g.Branch, Worktree: g.Worktree}
}

func (p *PendingRef) wire() *wire.PendingRequest {
	if p == nil {
		return nil
	}
	return &wire.PendingRequest{ID: p.ID, Kind: wire.RequestKind(p.Kind), CreatedAt: wire.Time(p.CreatedAt)}
}

func (t BackgroundTask) wire() wire.SessionBackgroundTask {
	return wire.SessionBackgroundTask{
		ID: t.ID, Kind: t.Kind, Title: t.Title, ItemID: wire.Opt(t.ItemID), StartedAt: wire.TimePtr(t.StartedAt),
		AgentType: wire.Opt(t.AgentType), Tools: wire.Opt(int64(t.Tools)), LastTool: wire.Opt(t.LastTool),
		Output: wire.Opt(t.Output), Command: wire.Opt(t.Command), Cwd: wire.Opt(t.Cwd), Status: wire.Opt(wire.BackgroundTaskStatus(t.Status)),
		EndedAt: wire.TimePtr(t.EndedAt), ExitCode: exitCode(t.ExitCode), CanStop: &t.CanStop,
	}
}

func exitCode(c *int) *int64 {
	if c == nil {
		return nil
	}
	return ptr(int64(*c))
}

func (f *Failure) wire() *wire.SessionFailure {
	if f == nil {
		return nil
	}
	return &wire.SessionFailure{Class: f.Class, Message: f.Message, ResetAt: wire.TimePtr(f.ResetAt)}
}

func (c *ContextUsage) wire() *wire.ContextUsage {
	if c == nil {
		return nil
	}
	return &wire.ContextUsage{Used: c.Used, Window: c.Window}
}

func (f *ForkedFrom) wire() *wire.SessionForkedFrom {
	if f == nil {
		return nil
	}
	return &wire.SessionForkedFrom{
		SessionID: f.SessionID, Title: f.Title, ItemID: wire.Opt(f.ItemID), TurnID: f.TurnID, NativeID: f.NativeID,
		NativeTurnID: wire.Opt(f.NativeTurnID), Inexact: wire.Opt(f.Inexact),
	}
}

func (r *Reminder) wire() *wire.SessionReminder {
	if r == nil {
		return nil
	}
	return &wire.SessionReminder{At: wire.Time(r.At), FiredAt: wire.TimePtr(r.FiredAt)}
}

func (t *Turn) wire() wire.SessionTurn {
	return wire.SessionTurn{
		ID: t.ID, SessionID: t.SessionID, Ordinal: int64(t.Ordinal), Status: wire.TurnStatus(t.Status), Trigger: t.Trigger,
		NativeID: t.NativeID, ContinuationOf: t.ContinuationOf, StartedAt: wire.Time(t.StartedAt),
		EndedAt: wire.TimePtr(t.EndedAt), Usage: t.Usage.wire(), Failure: t.Failure.wire(),
	}
}

func (u *Usage) wire() *wire.SessionUsage {
	if u == nil {
		return nil
	}
	return &wire.SessionUsage{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Reasoning: u.Reasoning}
}

func (i *Item) wire() wire.SessionItem {
	return wire.SessionItem{
		ID: i.ID, SessionID: i.SessionID, TurnID: i.TurnID, ParentItemID: i.ParentItemID, Ordinal: int64(i.Ordinal),
		Type: i.Type, Status: wire.ItemStatus(i.Status), StartedAt: wire.Time(i.StartedAt), EndedAt: wire.TimePtr(i.EndedAt),
		NativeID: i.NativeID, Body: i.Body,
	}
}

func (r *Request) wire() wire.SessionRequest {
	return wire.SessionRequest{
		ID: r.ID, SessionID: r.SessionID, TurnID: r.TurnID, ItemID: r.ItemID, Kind: wire.RequestKind(r.Kind), Status: wire.RequestStatus(r.Status),
		Title: r.Title, Detail: r.Detail, Options: wire.Each(r.Options, Option.wire), Questions: wire.Each(r.Questions, Question.wire),
		Answer: wire.AnswerBy(r.Answer), Resolution: r.Resolution.wire(), CreatedAt: wire.Time(r.CreatedAt),
	}
}

func (o Option) wire() wire.SessionRequestOption {
	return wire.SessionRequestOption{Decision: o.Decision, Label: o.Label, Warning: wire.Opt(o.Warning)}
}

func (q Question) wire() wire.SessionQuestion {
	return wire.SessionQuestion{
		ID: q.ID, Text: q.Text, Header: wire.Opt(q.Header), Options: wire.Each(q.Options, QuestionOption.wire), Multi: q.Multi,
		FreeText: q.FreeText, Optional: wire.Opt(q.Optional), Default: q.Default, Input: wire.Opt(wire.Input(q.Input)),
	}
}

func (o QuestionOption) wire() wire.Option {
	return wire.Option{Label: o.Label, Description: wire.Opt(o.Description)}
}

func (r *Resolution) wire() *wire.SessionResolution {
	if r == nil {
		return nil
	}
	return &wire.SessionResolution{
		Decision: wire.Opt(r.Decision), Answers: r.Answers, Feedback: wire.Opt(r.Feedback), By: r.By, Via: wire.Opt(r.Via),
		At: wire.Time(r.At),
	}
}

func (e Event) wire() wire.SessionEvent {
	return wire.SessionEvent{Seq: e.Seq, At: wire.Time(e.At), CommandID: e.CommandID, Type: e.Type, SessionID: e.SessionID, Entity: e.Entity}
}

func (s *Snapshot) wire() *wire.SessionSnapshot {
	return &wire.SessionSnapshot{
		Seq: s.Seq, Session: s.Session.Wire(), Turns: wire.Each(s.Turns, (*Turn).wire), Items: wire.Each(s.Items, (*Item).wire),
		Requests: wire.Each(s.Requests, (*Request).wire), HasMore: s.HasMore,
	}
}

func (p *Page) wire() wire.SessionPage {
	return wire.SessionPage{
		Items: wire.Each(p.Items, (*Item).wire), Turns: wire.Each(p.Turns, (*Turn).wire), Requests: wire.Each(p.Requests, (*Request).wire),
		HasMore: p.HasMore,
	}
}

func (r *Recent) wire() wire.SessionRecent {
	return wire.SessionRecent{Session: r.Session.Wire(), WaitingOn: r.Waiting.wire(), Entries: wire.Each(r.Entries, RecentEntry.wire), HasMore: r.HasMore}
}

func (e RecentEntry) wire() wire.SessionRecentEntry {
	return wire.SessionRecentEntry{
		Kind: e.Kind, At: wire.Time(e.At), Text: e.Text, Status: wire.Opt(e.Status), Detail: wire.Opt(e.Detail),
		Clipped: wire.Opt(e.Clipped),
	}
}

func (r *RecentRequest) wire() *wire.SessionRecentRequest {
	if r == nil {
		return nil
	}
	return &wire.SessionRecentRequest{
		ID: r.ID, Kind: wire.RequestKind(r.Kind), Title: r.Title, Tool: wire.Opt(r.Tool), Command: wire.Opt(r.Command), Paths: r.Paths,
		Plan: wire.Opt(r.Plan), Detail: wire.Opt(r.Detail), AnswerBy: wire.Opt(wire.AnswerBy(r.AnswerBy)), Options: wire.Each(r.Options, Option.wire),
		Questions: wire.Each(r.Questions, Question.wire), CreatedAt: wire.Time(r.CreatedAt),
	}
}

func (d *Details) wire() wire.SessionDetails {
	return wire.SessionDetails{
		FetchedAt: wire.Time(d.FetchedAt), Context: d.Context.wire(), MCPServers: wire.Each(d.MCPServers, MCPServer.wire),
		Total: d.Total.wire(), LastTurn: d.LastTurn.wire(), Dormant: wire.Opt(d.Dormant),
	}
}

func (c *ContextDetail) wire() *wire.SessionContext {
	if c == nil {
		return nil
	}
	return &wire.SessionContext{
		Used: c.Used, Window: c.Window, AutoCompactAt: wire.Opt(c.AutoCompactAt),
		Parts:       wire.Each(c.Parts, func(p ContextPart) wire.Part { return wire.Part{Name: p.Name, Tokens: p.Tokens, Kind: p.Kind} }),
		MemoryFiles: wire.Each(c.MemoryFiles, func(f ContextFile) wire.MemoryFile { return wire.MemoryFile{Path: f.Path, Tokens: f.Tokens} }),
		MCPTools:    int64(c.MCPTools), Skills: int64(c.Skills), Commands: int64(c.Commands),
	}
}

func (m MCPServer) wire() wire.SessionMCPServer {
	return wire.SessionMCPServer{
		Name: m.Name, Status: m.Status, Tools: int64(m.Tools), Scope: wire.Opt(m.Scope), Error: wire.Opt(m.Error),
		SignIn: wire.Opt(m.SignIn),
	}
}

func (u FolderUse) wire() wire.FolderUse {
	return wire.FolderUse{Path: u.Path, LastUsed: wire.Time(u.LastUsed)}
}

func (d *worktreeDraft) wire() wire.WorktreeDraft {
	return wire.WorktreeDraft{SessionID: d.SessionID, Text: d.Text, Images: d.Images, MessageID: d.MessageID}
}
