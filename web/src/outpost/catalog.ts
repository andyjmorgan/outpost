// What a machine's agents offer: their models, and the signed-in account's usage limits
// (docs/contract.md, section 10). The machine asks each CLI and caches the answer.

import { connect } from './hosts'
import type { Harness } from './sessions'

export interface Model {
  id: string
  label: string
  description?: string
  efforts?: string[]
  default?: boolean
  /** The full model name this id stands for, when the id is an alias. */
  resolved?: string
}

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

export interface Models {
  models: Model[]
  fetchedAt: string
}

export interface Limit {
  id: string
  label: string
  /** 0 to 100. */
  usedPercent: number
  resetsAt?: string
  windowSeconds?: number
}

export interface Usage {
  limits: Limit[]
  plan?: string
  /** Why there are no limits: 'unsupported' (the account has none) or 'failed'. */
  reason?: 'unsupported' | 'failed' | string
  fetchedAt: string
}

/** The models an agent's CLI offers on a machine. */
export async function listModels(hostId: string, harness: Harness): Promise<Models> {
  const res = await (await connect(hostId)).call<Models>('models.list', { harness }, 60000)
  return { ...res, models: res.models ?? [] }
}

/** The account's usage limits for an agent on a machine. */
export async function readUsage(hostId: string, harness: Harness): Promise<Usage> {
  const res = await (await connect(hostId)).call<Usage>('usage.read', { harness }, 60000)
  return { ...res, limits: res.limits ?? [] }
}

export interface HarnessUsage {
  id: Harness
  usedPercent?: number
  fableUsedPercent?: number
}

/** Compare the fullest account-wide window for each installed agent. The caller's order breaks ties. */
export async function lowestUsageHarness(hostId: string, installed: Harness[]): Promise<HarnessUsage | undefined> {
  if (!installed.length) return undefined
  const choices = await Promise.all(installed.map(async (id) => {
    const usage = await readUsage(hostId, id).catch(() => undefined)
    // Claude also reports model-specific limits and an optional extra-spend budget.
    const limits = (usage?.limits ?? []).filter((limit) => Number.isFinite(limit.usedPercent))
    const windows = limits.filter((limit) => id === 'codex' || limit.id === 'five_hour' || limit.id === 'seven_day')
    return {
      id,
      usedPercent: windows.length ? Math.max(...windows.map((w) => w.usedPercent)) : undefined,
      fableUsedPercent: id === 'claude' ? limits.find((limit) => limit.id === 'seven_day_fable')?.usedPercent : undefined,
    }
  }))
  return choices.reduce((best, choice) =>
    (choice.usedPercent ?? Infinity) < (best.usedPercent ?? Infinity) ? choice : best
  )
}
