import { command, refusal, type Session } from '../outpost/sessions'
import type { AgentSchedule, ScheduleState } from './schedule'
import { connect } from '../outpost/hosts'
import { RpcError } from '../outpost/connection'
import type { AgentProfile } from './AgentProfileDialog'

export async function readProfile(machine: string, session: Session) {
  const conn = await connect(machine)
  // A named agent's definition carries its profile and revision.
  const data = (await conn.call('agents.readDefinition', { id: session.id })) as Omit<AgentProfile, 'machine' | 'mode' | 'model' | 'plan'> &
    Partial<Pick<AgentProfile, 'mode' | 'model' | 'plan'>> & { revision: string }
  // Earlier hosts return only the definition. Their session watch carries the run settings.
  const profile: AgentProfile = {
    machine, cwd: data.cwd, name: data.name, job: data.job, harness: data.harness, iconUrl: data.iconUrl ?? '', iconColor: data.iconColor, prompt: data.prompt,
    mode: data.mode ?? session.mode, plan: data.plan ?? session.plan, model: (data.mode ? data.model : session.model) ?? '', effort: session.effort ?? '',
  }
  return { profile, revision: data.revision }
}

export class ProfileSaveError extends Error {
  constructor(readonly profile: AgentProfile, readonly revision: string | undefined, cause: unknown) {
    super(`Profile saved. Runtime settings: ${refusal(cause)}`)
  }
}

export async function saveProfile(id: string, { machine, effort, ...fields }: AgentProfile, revision?: string) {
  const conn = await connect(machine)
  const saved = (await conn.call('agents.saveProfile', { id, ...fields, revision }, 30000)) as Session
  // Older machines ignore the new fields. Use their existing session command for any
  // difference. Retrying the same profile save keeps its original permanent chat.
  const configure: Record<string, unknown> = {}
  if (saved.mode !== fields.mode || saved.plan !== fields.plan || (saved.model ?? '') !== fields.model) {
    Object.assign(configure, { mode: fields.mode, plan: fields.plan, model: fields.model })
  }
  if (effort !== undefined && effort !== (saved.effort ?? '')) configure.effort = effort
  if (Object.keys(configure).length) {
    try { await command(machine, 'session.configure', id, configure) } catch (error) {
      throw new ProfileSaveError({ ...fields, machine, mode: saved.mode, plan: saved.plan, model: saved.model ?? '', effort: saved.effort ?? '' }, saved.agent?.revision, error)
    }
  }
  return saved
}

export async function setAgentFavorite(machine: string, sessionId: string, favorite: boolean) {
  const conn = await connect(machine)
  await conn.call('agents.setFavorite', { sessionId, action: favorite ? 'add' : 'remove' })
}

export async function readSchedule(machine: string, sessionId: string) {
  return (await connect(machine)).call('agents.getSchedule', { sessionId }) as Promise<ScheduleState>
}

export async function saveSchedule(machine: string, sessionId: string, schedule: AgentSchedule | null, revision: string) {
  const connection = await connect(machine)
  try {
    return await connection.call('agents.setSchedule', { sessionId, schedule, cancel: !schedule, revision }, 30_000) as ScheduleState
  } catch (error) {
    if (schedule?.kind === 'interval' && refusal(error).includes('choose once or daily')) {
      throw new Error('Update the Outpost host on this machine to use hourly schedules.')
    }
    throw error
  }
}

/** Cancels one pending wake. One that has run or gone already is not an error. */
export async function cancelWake(machine: string, sessionId: string, id: string) {
  try {
    await (await connect(machine)).call('agents.setWake', { sessionId, cancel: true, id }, 30_000)
  } catch (error) {
    if (!(error instanceof RpcError && error.code === 404)) throw error
  }
}

export async function deleteAgent(machine: string, id: string) {
  const conn = await connect(machine)
  await conn.call('agents.delete', { id }, 30000)
}

export async function readNamedTriggerState(machine: string, sessionId: string): Promise<ScheduleState> {
  const connection = await connect(machine)
  const [named, wakes] = await Promise.all([connection.call('agents.listSchedules', { sessionId }), connection.call('agents.listWakes', { sessionId })])
  return { schedule: null, revision: '', namedSchedules: named.schedules, wakes: wakes.wakes }
}
