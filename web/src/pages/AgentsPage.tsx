import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { Bot, ChevronRight, Plus } from 'lucide-react'
import { AgentProfileDialog } from '../agents/AgentProfileDialog'
import { chatPath } from '../outpost/sessions'
import { saveProfile } from '../agents/profiles'
import { HarnessLabel, SessionIcon } from '../components/HarnessIcon'
import { ListCard, ListEmpty } from '../components/ListCard'
import { PageHeader } from '../components/PageHeader'
import { StatusPill } from '../components/StatusPill'
import { useActivity } from '../session/activity'
import { sessionState } from '../session/SessionRow'
import { Button } from '../ui/components/button'

export function AgentsPage() {
  const { rows, hosts, machines, loaded } = useActivity()
  const [creating, setCreating] = useState('')
  const navigate = useNavigate()
  const choices = hosts.filter((host) => host.manageAgents).map((host) => ({ id: host.hostId, name: host.machine }))
  const agents = rows.filter((row) => row.session.agent).sort((a, b) => a.title.localeCompare(b.title))
  return (
    <>
      <PageHeader title="Agents" actions={<Button variant="primary" disabled={!choices.length} onClick={() => setCreating(crypto.randomUUID())}><Plus /><span>Create agent</span></Button>} />
      <ListCard>
        {!agents.length && <ListEmpty icon={Bot} title={!loaded ? 'Loading agents…' : choices.length ? 'No agents yet' : 'No available home machine'}
          hint={!loaded ? undefined : choices.length ? 'Create an agent to start its permanent chat.' : <Link to="/machines" className="underline underline-offset-2">Manage machines</Link>} />}
        <div className="divide-y divide-border">
          {agents.map(({ hostId, machine, title, session }) => {
            const profile = session.agent!
            const status = sessionState(session)
            return (
              <Link key={hostId + session.id} to={chatPath(hostId, session)} aria-label={`Open ${title}`}
                className="flex items-center gap-3 px-4 py-3 hover:bg-elevated focus-visible:bg-elevated">
                <SessionIcon session={session} size="inline" working={status.live} count={session.backgroundTasks?.length} />
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm font-semibold">{title}</span>
                  <span className="block truncate text-xs text-muted-foreground">{profile.job}</span>
                  <span className="block truncate text-xs text-faint-foreground md:hidden">{machine}</span>
                </span>
                <span className="hidden min-w-0 flex-1 truncate text-sm text-muted-foreground md:block">{machine}</span>
                <span className="hidden w-28 text-xs text-muted-foreground md:block"><HarnessLabel harness={session.harness} /></span>
                <StatusPill tone={status.tone}>{status.label}</StatusPill>
                <ChevronRight className="size-4 text-faint-foreground" />
              </Link>
            )
          })}
        </div>
      </ListCard>
      {machines && (machines.total > machines.online || machines.unreachable > 0) && <p className="text-xs text-muted-foreground">Agents appear when their home machine is connected.</p>}
      {creating && <AgentProfileDialog machines={choices} onClose={() => setCreating('')} onSave={async (profile) => {
        const session = await saveProfile(creating, profile)
        navigate(chatPath(profile.machine, session))
      }} />}
    </>
  )
}
