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
  pools?: { name: string; usedPercent: number }[]
  usedPercent?: number
  fableUsedPercent?: number
}

export async function readHarnessUsage(hostId: string, choice: HarnessChoice): Promise<HarnessUsage> {
  const { id, profile } = choice
  const usage = await readUsage(hostId, id, profile).catch(() => undefined)
  const limits = (usage?.limits ?? []).filter(limit => Number.isFinite(limit.usedPercent))
  const windows = limits.filter(limit => {
    if (id === 'antigravity') return limit.id.startsWith('gemini-')
    // Codex and Grok report only the windows a session draws on; Grok has the one, by the week.
    return id === 'codex' || id === 'grok' || limit.id === 'five_hour' || limit.id === 'seven_day'
  })
  return {
    ...choice,
    usedPercent: windows.length ? Math.max(...windows.map(w => w.usedPercent)) : undefined,
    fableUsedPercent: id === 'claude' ? limits.find(limit => limit.id === 'seven_day_fable')?.usedPercent : undefined,
    pools: id === 'antigravity' ? quotaGroups(limits).map(({ name, tightest }) => ({
      name: name || tightest.label, usedPercent: tightest.usedPercent,
    })) : undefined,
  }
}

export interface HeadroomChoice extends HarnessUsage {
  gemini?: { models: Model[]; suggestedModel: string }
}

/** Compare each subscription's tightest window, preserving the caller's order on ties. */
export async function lowestUsageHarness(hostId: string, installed: HarnessChoice[], lastGeminiModel?: string): Promise<HeadroomChoice | undefined> {
  const choices = await Promise.all(installed.map(choice => readHarnessUsage(hostId, choice)))
  choices.sort((a, b) => (a.usedPercent ?? Infinity) - (b.usedPercent ?? Infinity))
  for (const choice of choices) {
    if (choice.id !== 'antigravity') return choice
    const models = (await listModels(hostId, choice.id, choice.profile).catch(() => undefined))?.models ?? []
    const native = models.filter(model => model.id.startsWith('gemini-'))
    const model = native.find(m => m.id === lastGeminiModel) ?? native.find(m => m.default) ?? native[0]
    if (model) return { ...choice, gemini: { models, suggestedModel: model.id } }
  }
}
