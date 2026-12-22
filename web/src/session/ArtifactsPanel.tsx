import type { SessionArtifact } from './artifactRow'
import type { Previewed } from './ArtifactPreview'

// The side pane's Artifacts tab: every artifact this session made on claude.ai, newest change
// first. It is read from the session's own steps, so it lists nothing made anywhere else.

/** The setting a machine needs before Claude Code offers a session its artifact tools (AGENTS.md). */
export const ARTIFACTS_SETTING = 'OUTPOST_CLAUDE_ENTRYPOINT=claude-vscode'

export function ArtifactsPanel({ artifacts, onPreview }: { artifacts: SessionArtifact[]; onPreview: (artifact: Previewed) => void }) {
  if (artifacts.length === 0) {
    return (
      <div data-testid="artifacts-empty" className="space-y-2 px-4 py-3 text-xs leading-5 text-muted-foreground">
        <p>No artifacts yet.</p>
        <p>
          Claude can make one when the machine sets <code className="rounded bg-code px-1 py-0.5 font-mono text-[11.5px] text-code-foreground">{ARTIFACTS_SETTING}</code> in
          the environment its sessions run in. Sessions started after that have Claude Code&apos;s artifact tools.
        </p>
      </div>
    )
  }
  return (
    <ul data-testid="artifacts-list" className="min-h-0 flex-1 overflow-y-auto">
      {artifacts.map((a) => (
        <li key={a.url} className="border-b border-border px-4 py-2.5 wrap-anywhere">
          <div className="text-[13px] leading-5">{a.title || 'Untitled artifact'}</div>
          <div className="mt-0.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs leading-4">
            <a className="session-link text-foreground" href={a.url} target="_blank" rel="noopener noreferrer">Open on claude.ai</a>
            {a.source ? (
              <button type="button" className="session-link cursor-pointer text-foreground" onClick={() => onPreview({ title: a.title, url: a.url, source: a.source! })}>Preview</button>
            ) : null}
            {a.changes > 0 ? <span className="text-muted-foreground">{a.changes === 1 ? 'Updated once' : `Updated ${a.changes} times`}</span> : null}
          </div>
        </li>
      ))}
    </ul>
  )
}
