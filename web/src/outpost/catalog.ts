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
