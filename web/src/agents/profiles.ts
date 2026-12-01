import { command, type Session } from '../outpost/sessions'
import type { AgentSchedule, ScheduleState } from './ScheduleFields'
import { connect } from '../outpost/hosts'
import type { AgentProfile } from './AgentProfileDialog'

export async function readProfile(machine: string, session: Session) {
  const conn = await connect(machine)
  const data = await conn.call<Omit<AgentProfile, 'machine' | 'mode' | 'model' | 'plan'> &
    Partial<Pick<AgentProfile, 'mode' | 'model' | 'plan'>> & { revision: string }>('agents.readDefinition', { id: session.id })
  // Earlier hosts return only the definition. Their session watch carries the run settings.
  const profile: AgentProfile = {
    machine, name: data.name, job: data.job, harness: data.harness, iconUrl: data.iconUrl ?? '', prompt: data.prompt,
    mode: data.mode ?? session.mode, plan: data.plan ?? session.plan, model: (data.mode ? data.model : session.model) ?? '', effort: session.effort ?? '',
  }
  return { profile, revision: data.revision }
}

export async function saveProfile(id: string, { machine, effort, ...fields }: AgentProfile, revision?: string) {
  const conn = await connect(machine)
  const saved = await conn.call<Session>('agents.saveProfile', { id, ...fields, revision }, 30000)
  // Older machines ignore the new fields. Use their existing session command for any
  // difference. Retrying the same profile save keeps its original permanent chat.
  const configure: Record<string, unknown> = {}
  if (saved.mode !== fields.mode || saved.plan !== fields.plan || (saved.model ?? '') !== fields.model) {
    Object.assign(configure, { mode: fields.mode, plan: fields.plan, model: fields.model })
  }
  if (effort !== undefined && effort !== (saved.effort ?? '')) configure.effort = effort
  if (Object.keys(configure).length) await command(machine, 'session.configure', id, configure)
  return saved
}

export async function readSchedule(machine: string, sessionId: string) {
  return (await connect(machine)).call<ScheduleState>('agents.getSchedule', { sessionId })
}

export async function saveSchedule(machine: string, sessionId: string, schedule: AgentSchedule | null, revision: string) {
  return (await connect(machine)).call<ScheduleState>('agents.setSchedule', { sessionId, schedule, cancel: !schedule, revision }, 30_000)
}

export async function deleteAgent(machine: string, id: string) {
  const conn = await connect(machine)
  await conn.call('agents.delete', { id }, 30000)
}
