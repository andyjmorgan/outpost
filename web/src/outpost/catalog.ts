// What a machine's agents offer: their models, and the signed-in account's usage limits
// (docs/contract.md, section 10). The machine asks each CLI and caches the answer.

import type { CatalogLimit, CatalogModel, ModelsListResult, UsageReadResult } from '@wire/hostWire'
import { connect } from './hosts'
import type { Harness } from './sessions'

export type Model = CatalogModel

const bare = (id: string) => id.replace(/\[[^\]]*\]$/, '')

/**
 * The listed model a session is running. A session may report the full name of a model that is
 * listed under an alias, or with a suffix; with no model of its own it runs the agent's default.
 */
export function modelOf(models: Model[] | null | undefined, id: string | null | undefined): Model | undefined {
  if (!models) return undefined
  if (!id) return models.find((m) => m.default)
  return models.find((m) => m.id === id) ?? models.find((m) => m.resolved === id) ?? models.find((m) => bare(m.id) === bare(id) || (m.resolved && bare(m.resolved) === bare(id)))
}

export type Models = ModelsListResult

/** reason, why there are no limits: 'unsupported' (the account has none) or 'failed'. */
export type Usage = UsageReadResult
export type Limit = CatalogLimit

/** The models an agent's CLI offers on a machine. */
export async function listModels(hostId: string, harness: Harness, profile?: string): Promise<Models> {
  const res = await (await connect(hostId)).call('models.list', { harness, profile }, 60000)
  return { ...res, models: res.models ?? [] }
}

/** The account's usage limits for an agent on a machine. */
export async function readUsage(hostId: string, harness: Harness, profile?: string): Promise<Usage> {
  const res = await (await connect(hostId)).call('usage.read', { harness, profile }, 60000)
  return { ...res, limits: res.limits ?? [] }
}

export interface HarnessChoice {
  id: Harness
  profile?: string
}

export function profileChoices(id: Harness, profiles?: string[]): HarnessChoice[] {
  return [{ id }, ...(profiles ?? []).map(profile => ({ id, profile }))]
}

/** Preserve the provider's window labels. Google reports separate pools on one subscription. */
export function quotaGroups(limits: Limit[]) {
  const groups = new Map<string, Limit[]>()
  for (const limit of limits) {
    const name = limit.group ?? ''
    if (!groups.has(name)) groups.set(name, [])
    groups.get(name)!.push(limit)
  }
  return Array.from(groups, ([name, windows]) => ({
    name, windows, tightest: windows.reduce((a, b) => a.usedPercent >= b.usedPercent ? a : b),
  }))
}

export interface HarnessUsage extends HarnessChoice {
  pools?: { name: string; usedPercent: number; resetsAt?: string }[]
  usedPercent?: number
  resetsAt?: string
  fableUsedPercent?: number
}

const HEADROOM_RESERVE = 0.1

function windowRate(limit: Limit, now: number): number {
  const remaining = Math.max(0, Math.min(1, (100 - limit.usedPercent) / 100))
  const spare = Math.max(0, remaining - HEADROOM_RESERVE)
  if (spare <= 0) return 0
  const at = limit.resetsAt ? Date.parse(limit.resetsAt) : NaN
  const fractionLeft = Number.isFinite(at) && at > now && limit.windowSeconds && limit.windowSeconds > 0
    ? Math.min(1, (at - now) / 1000 / limit.windowSeconds)
    : 1
  return spare / ((1 - HEADROOM_RESERVE) * fractionLeft)
}

/**
 * Expiring capacity available to spend before the next reset. Higher wins.
 * Each window is scored by usable capacity above the 10% reserve per remaining fraction of
 * that window. The longest window sets the pace; any shorter window (such as 5h) throttles
 * the score smoothly whenever it is running behind pace or below reserve.
 */
export function headroomScore(windows: Limit[], now = Date.now()): number | undefined {
  if (!windows.length) return undefined
  const maxWindow = Math.max(...windows.map(w => (w.windowSeconds && w.windowSeconds > 0 ? w.windowSeconds : 0)))
  const primary = maxWindow > 0
    ? windows.filter(w => !w.windowSeconds || w.windowSeconds <= 0 || w.windowSeconds === maxWindow)
    : windows
  const shorter = maxWindow > 0
    ? windows.filter(w => w.windowSeconds && w.windowSeconds > 0 && w.windowSeconds < maxWindow)
    : []
  const primaryRate = Math.min(...primary.map(w => windowRate(w, now)))
  const shortRate = shorter.length ? Math.min(...shorter.map(w => windowRate(w, now))) : 1
  return primaryRate <= 1 ? Math.min(primaryRate, shortRate) : primaryRate * Math.min(1, shortRate)
}

function tightestWindow(windows: Limit[], now: number): Limit | undefined {
  if (!windows.length) return undefined
  return windows.reduce((best, w) => {
    if (w.usedPercent !== best.usedPercent) return w.usedPercent > best.usedPercent ? w : best
    return windowRate(w, now) < windowRate(best, now) ? w : best
  })
}

function relevantWindows(id: Harness, limits: Limit[]): Limit[] {
  return limits.filter(limit => {
    if (id === 'antigravity') return limit.id.startsWith('gemini-')
    // Codex and Grok report only the windows a session draws on; Grok has the one, by the week.
    return id === 'codex' || id === 'grok' || limit.id === 'five_hour' || limit.id === 'seven_day'
  })
}

async function measureHarnessUsage(hostId: string, choice: HarnessChoice, now: number): Promise<{ usage: HarnessUsage; score?: number }> {
  const { id, profile } = choice
  const raw = await readUsage(hostId, id, profile).catch(() => undefined)
  const limits = (raw?.limits ?? []).filter(limit => Number.isFinite(limit.usedPercent))
  const windows = relevantWindows(id, limits)
  const tightest = tightestWindow(windows, now)
  const usage: HarnessUsage = {
    ...choice,
    usedPercent: tightest?.usedPercent,
    ...(tightest?.resetsAt ? { resetsAt: tightest.resetsAt } : {}),
    fableUsedPercent: id === 'claude' ? limits.find(limit => limit.id === 'seven_day_fable')?.usedPercent : undefined,
    pools: id === 'antigravity' ? quotaGroups(limits).map(({ name, windows: poolWindows }) => {
      const pool = tightestWindow(poolWindows, now) ?? poolWindows[0]
      return {
        name: name || pool.label,
        usedPercent: pool.usedPercent,
        ...(pool.resetsAt ? { resetsAt: pool.resetsAt } : {}),
      }
    }) : undefined,
  }
  return { usage, score: headroomScore(windows, now) }
}

export async function readHarnessUsage(hostId: string, choice: HarnessChoice, now = Date.now()): Promise<HarnessUsage> {
  return (await measureHarnessUsage(hostId, choice, now)).usage
}

export interface HeadroomChoice extends HarnessUsage {
  gemini?: { models: Model[]; suggestedModel: string }
}

/**
 * Compare subscriptions by expiring headroom (usable capacity above 10% remaining per fraction of
 * the window left before reset), falling back to raw remaining percentage on ties or below the
 * reserve, and preserving the caller's order when still tied.
 */
export async function lowestUsageHarness(
  hostId: string,
  installed: HarnessChoice[],
  lastGeminiModel?: string,
  now = Date.now(),
): Promise<HeadroomChoice | undefined> {
  const measured = await Promise.all(installed.map(choice => measureHarnessUsage(hostId, choice, now)))
  measured.sort((a, b) => {
    if (a.score === undefined && b.score === undefined) return 0
    if (a.score === undefined) return 1
    if (b.score === undefined) return -1
    if (a.score !== b.score) return b.score - a.score
    return (a.usage.usedPercent ?? Infinity) - (b.usage.usedPercent ?? Infinity)
  })
  for (const { usage: choice } of measured) {
    if (choice.id !== 'antigravity') return choice
    const models = (await listModels(hostId, choice.id, choice.profile).catch(() => undefined))?.models ?? []
    const native = models.filter(model => model.id.startsWith('gemini-'))
    const model = native.find(m => m.id === lastGeminiModel) ?? native.find(m => m.default) ?? native[0]
    if (model) return { ...choice, gemini: { models, suggestedModel: model.id } }
  }
}
