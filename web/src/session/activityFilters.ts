import type { Activity, ActivityRow } from './activity'

export interface ActivityFilter {
  machines: string[]
  repositories: string[]
  /** Only sessions flagged on this device. */
  flagged?: boolean
}

export interface FilterOption {
  id: string
  label: string
  detail?: string
}

// Cannot collide with a GitHub owner/name.
export const NO_REPOSITORY = ':none'
export const emptyActivityFilter = (): ActivityFilter => ({ machines: [], repositories: [] })
export const hasActivityFilter = (filter: ActivityFilter) => !!(filter.machines.length || filter.repositories.length || filter.flagged)

/** Use every confirmed GitHub repository, including one touched after the session started. */
export function activityRepositories(row: ActivityRow): string[] {
  return [...new Set((row.session.repositories ?? []).flatMap(repo => repo.github?.trim() ? [repo.github.trim().toLowerCase()] : []))]
}

/** OR within each category, AND between categories. No selection means all. */
export function filterActivity(rows: ActivityRow[], filter: ActivityFilter, isFlagged?: (row: ActivityRow) => boolean): ActivityRow[] {
  const machines = new Set(filter.machines)
  const repositories = new Set(filter.repositories)
  return rows.filter(row => {
    if (row.session.agent || (machines.size && !machines.has(row.hostId))) return false
    if (filter.flagged && !isFlagged?.(row)) return false
    if (!repositories.size) return true
    const repos = activityRepositories(row)
    return repos.length ? repos.some(repo => repositories.has(repo)) : repositories.has(NO_REPOSITORY)
  })
}

/** Derive choices from the full activity list, so applying a filter never hides other choices. */
export function activityFilterOptions(rows: ActivityRow[], hosts: Activity['hosts'], selected: ActivityFilter) {
  const machines = new Map<string, FilterOption>(hosts.map(host => [host.hostId, { id: host.hostId, label: host.machine }]))
  const repositories = new Map<string, FilterOption>()
  let noRepository = false
  for (const row of rows) {
    if (row.session.agent) continue
    machines.set(row.hostId, { id: row.hostId, label: row.machine })
    const repos = activityRepositories(row)
    if (!repos.length) noRepository = true
    for (const id of repos) repositories.set(id, { id, label: id.split('/').at(-1)!, detail: id.split('/')[0] })
  }
  // Keep a selected choice removable when its last session or machine goes away.
  for (const id of selected.machines) if (!machines.has(id)) machines.set(id, { id, label: id, detail: 'Unavailable' })
  for (const id of selected.repositories) if (id !== NO_REPOSITORY && !repositories.has(id)) {
    repositories.set(id, { id, label: id.split('/').at(-1)!, detail: id.split('/')[0] })
  }
  const sort = (a: FilterOption, b: FilterOption) => a.label.localeCompare(b.label) || a.id.localeCompare(b.id)
  const repos = [...repositories.values()].sort(sort)
  if (noRepository || selected.repositories.includes(NO_REPOSITORY)) repos.push({ id: NO_REPOSITORY, label: 'No GitHub repository' })
  return { machines: [...machines.values()].sort(sort), repositories: repos }
}

export function activityFilterSummary(ids: string[], options: FilterOption[]) {
  const selected = ids.map(id => {
    const option = options.find(item => item.id === id)
    if (!option) return id
    // Two organizations may have a repository with the same name.
    return options.some(other => other.id !== id && other.label === option.label) && option.detail ? `${option.detail}/${option.label}` : option.label
  })
  const full = ids.map(id => {
    const option = options.find(item => item.id === id)
    return option?.detail && id.includes('/') ? id : option?.label ?? id
  }).join(', ')
  return { short: selected.length ? `${selected[0]}${selected.length > 1 ? ` +${selected.length - 1}` : ''}` : '', full }
}
