// GitHub, through this server. The server keeps the account's GitHub sign-in (an OAuth app's
// token); this browser only asks it to list repositories and branches. A machine asks the server
// for the token itself when it clones, so it never passes through here.
import { api } from '../auth'
import { linkTarget } from '../lib'

export interface GitHubStatus {
  /** The server has an OAuth app set up. */
  available: boolean
  connected: boolean
  needsReconnect?: boolean
  verificationUnavailable?: boolean
  login?: string
  connectedAt?: string
}

export interface GitHubRepo {
  fullName: string
  defaultBranch: string
  private: boolean
  description?: string
  pushedAt: string
}

/** What the machine advertises when session.start takes worktree.github. */
export const GITHUB_CAPABILITY = 'session.github'

/** The folder a machine clones a repository into, under its home (gitops.GitHubReposDir). */
export const githubFolder = (home: string, repo: string) => `${home.replace(/\/+$/, '')}/outpost/repos/${repo.toLowerCase()}`

export class GitHubConnectionError extends Error {}

async function json<T>(res: Response): Promise<T> {
  if (!res.ok) {
    const message = (await res.text()).trim() || `GitHub request failed (${res.status})`
    if (res.status === 409) throw new GitHubConnectionError(message)
    throw new Error(message)
  }
  return res.json() as Promise<T>
}

export const githubStatus = (verify = false) => api(verify ? '/api/v1/github?verify=1' : '/api/v1/github', { cache: 'no-store' }).then((r) => json<GitHubStatus>(r))

/** Starts a connection: goes to GitHub, which comes back to Preferences → Integrations. */
export async function connectGitHub(): Promise<void> {
  const { url } = await api('/api/v1/github/authorize', { method: 'POST' }).then((r) => json<{ url: string }>(r))
  // Only a web address, and not one dressed up with a name before its host.
  const link = linkTarget(url)
  if (!link || link.hasCredentials) throw new Error('GitHub sign-in could not start.')
  window.location.assign(link.href)
}

/** Forgets the sign-in; false when GitHub could not revoke the grant, which is then the person's to remove. */
export async function disconnectGitHub(): Promise<boolean> {
  const res = await api('/api/v1/github', { method: 'DELETE' })
  if (!res.ok) throw new Error('GitHub could not be disconnected.')
  const { revoked } = (await res.json()) as { revoked: boolean }
  return revoked
}

export const githubRepos = (q = '') =>
  api('/api/v1/github/repos' + (q ? '?q=' + encodeURIComponent(q) : ''), { cache: 'no-store' })
    .then((r) => json<{ repos: GitHubRepo[] }>(r))
    .then((r) => r.repos)

export const githubBranches = (repo: string) =>
  api('/api/v1/github/branches?repo=' + encodeURIComponent(repo), { cache: 'no-store' }).then((r) => json<{ repo: GitHubRepo; branches: string[] }>(r))
