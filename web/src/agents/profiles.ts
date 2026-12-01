import type { Session } from '../outpost/sessions'
import { connect } from '../outpost/hosts'
import type { AgentProfile } from './AgentProfileDialog'

export async function readProfile(machine: string, id: string) {
  const conn = await connect(machine)
  const data = await conn.call<Omit<AgentProfile, 'machine'> & { revision: string }>('agents.readDefinition', { id })
  return { ...data, machine }
}

export async function saveProfile(id: string, { machine, ...fields }: AgentProfile, revision?: string) {
  const conn = await connect(machine)
  return conn.call<Session>('agents.saveProfile', { id, ...fields, revision }, 30000)
}
