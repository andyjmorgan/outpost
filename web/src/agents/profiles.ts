import { command, type Session } from '../outpost/sessions'
import { connect } from '../outpost/hosts'
import type { AgentProfile } from './AgentProfileDialog'

export async function readProfile(machine: string, session: Session) {
  const conn = await connect(machine)
  const data = await conn.call<Omit<AgentProfile, 'machine' | 'mode' | 'model' | 'plan'> &
    Partial<Pick<AgentProfile, 'mode' | 'model' | 'plan'>> & { revision: string }>('agents.readDefinition', { id: session.id })
  // Earlier hosts return only the definition. Their session watch carries the run settings.
  return { ...data, machine, mode: data.mode ?? session.mode, plan: data.plan ?? session.plan, model: (data.mode ? data.model : session.model) ?? '' }
}

export async function saveProfile(id: string, { machine, ...fields }: AgentProfile, revision?: string) {
  const conn = await connect(machine)
  const saved = await conn.call<Session>('agents.saveProfile', { id, ...fields, revision }, 30000)
  // Older machines ignore the new fields. Use their existing session command for any
  // difference. Retrying the same profile save keeps its original permanent chat.
  if (saved.mode !== fields.mode || saved.plan !== fields.plan || (saved.model ?? '') !== fields.model) {
    await command(machine, 'session.configure', id, { mode: fields.mode, plan: fields.plan, model: fields.model })
  }
  return saved
}
