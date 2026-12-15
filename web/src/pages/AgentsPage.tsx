import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { ArchiveRestore, Bot, Clock, FileArchive, MoveRight, Pencil, Star, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { AgentTransferDialog, type AgentTransfer } from '../agents/AgentTransferDialog'
import { useFeature } from '../features'
import { Button } from '../ui/components/button'
import { AgentProfileDialog } from '../agents/AgentProfileDialog'
import { canEditAgent, machineChoice, useAgentEditor } from '../agents/useAgentEditor'
import { chatPath, refusal } from '../outpost/sessions'
import { setAgentFavorite, saveProfile } from '../agents/profiles'
import { HarnessLabel, SessionIcon } from '../components/HarnessIcon'
import { ListCard, ListEmpty, PageRow, PageRows, RowColumn, RowMenu } from '../components/ListCard'
import { PageAddButton, PageHeader } from '../components/PageHeader'
import { useActivity } from '../session/activity'
import { rowKey } from '../session/rowKey'
import { sessionState } from '../session/SessionRow'
import { DropdownMenuItem, DropdownMenuSeparator } from '../ui/components/dropdown-menu'

export function AgentsPage() {
  const { rows, hosts, machines, loaded } = useActivity()
  const migration = useFeature('agent_migration')
  const [transfer, setTransfer] = useState<AgentTransfer>()
  const [creating, setCreating] = useState('')
  const { edit: openEditor, remove, opening, dialogs } = useAgentEditor()
  const navigate = useNavigate()
  const choices = hosts.filter((host) => host.manageAgents).map(machineChoice)
  const agents = rows.filter((row) => row.session.agent).sort((a, b) => a.title.localeCompare(b.title))
  return (
    <>
      <PageHeader title="Agents" actions={<>
        {migration && hosts.some(h => h.agentTransfers) && <Button variant="outline" size="sm" aria-label="Restore agent from ZIP" title="Restore agent from ZIP" onClick={() => setTransfer({ kind: 'restore' })}>
          <ArchiveRestore /> <span>Restore</span>
        </Button>}
        <PageAddButton label="Add an agent" disabled={!choices.length || !!opening} onClick={() => setCreating(crypto.randomUUID())} />
      </>} />
      {!agents.length && <ListCard>
        <ListEmpty icon={Bot} title={!loaded ? 'Loading agents…' : choices.length ? 'No agents yet' : 'No available home machine'}
          hint={!loaded ? undefined : choices.length ? 'Add an agent to start its permanent chat.' : <Link to="/machines" aria-label="Manage machines" className="underline underline-offset-2">Machines</Link>} />
      </ListCard>}
      {!!agents.length && <PageRows>
          {agents.map((row) => {
            const { hostId, machine, title, session } = row
            const host = hosts.find((h) => h.hostId === hostId)
            const profile = session.agent!
            const status = sessionState(session)
            const canEdit = canEditAgent(host)
            return (
              <PageRow key={rowKey(row)} to={chatPath(hostId, session, session.pendingRequest?.id)} label={`Open ${title}`}
                description={profile.favoritedAt ? 'Favorite' : undefined}
                mark={<SessionIcon session={session} size="lg" working={status.live} count={session.backgroundTasks?.length} />}
                title={title} badge={profile.favoritedAt ? <Star aria-hidden="true" className="size-2.5 shrink-0 fill-current text-muted-foreground" /> : null}
                sub={profile.pendingTimers ? 'Timers on hold' : profile.job} narrow={machine} status={status}
                columns={<>
                  <RowColumn>{machine}</RowColumn>
                  <RowColumn fixed><HarnessLabel harness={session.harness} /></RowColumn>
                </>}
                menu={host && (canEdit || host.favoriteAgents || host.deleteAgents) && (
                  <RowMenu title={title} busy={opening === rowKey(row)} disabled={!!opening || row.stale}>
                    {(host.favoriteAgents || host.manageAgents) && (
                      <DropdownMenuItem disabled={!host.favoriteAgents}
                        onSelect={() => void setAgentFavorite(hostId, session.id, !profile.favoritedAt).catch((e) => toast.error(refusal(e)))}>
                        <Star fill={profile.favoritedAt ? 'currentColor' : 'none'} />
                        <span>{profile.favoritedAt ? 'Unfavorite' : 'Favorite'}
                          {!host.favoriteAgents && <span className="block text-xs">Update Outpost on {machine} to use favorites.</span>}
                        </span>
                      </DropdownMenuItem>
                    )}
                    {canEdit && <DropdownMenuItem onSelect={() => void openEditor(row, host)}><Pencil /> Edit</DropdownMenuItem>}
                    {migration && host.agentTransfers && (profile.pendingTimers ?
                      <DropdownMenuItem onSelect={() => setTransfer({ kind: 'timers', row })}><Clock /> Restore timers…</DropdownMenuItem>
                      : <>
                        <DropdownMenuItem onSelect={() => setTransfer({ kind: 'backup', row })}><FileArchive /> Back up to ZIP…</DropdownMenuItem>
                        <DropdownMenuItem onSelect={() => setTransfer({ kind: 'move', row })}><MoveRight /> Move to machine…</DropdownMenuItem>
                      </>)}
                    {host.deleteAgents && <>
                      {(canEdit || host.favoriteAgents) && <DropdownMenuSeparator />}
                      <DropdownMenuItem danger onSelect={() => remove(row)}><Trash2 /> Delete</DropdownMenuItem>
                    </>}
                  </RowMenu>
                )} />
            )
          })}
      </PageRows>}
      {machines && (machines.total > machines.online || machines.unreachable > 0) && <p className="text-xs text-muted-foreground">Agents appear when their home machine is connected.</p>}
      {dialogs}
      {migration && transfer && <AgentTransferDialog action={transfer} hosts={hosts} close={() => setTransfer(undefined)} />}
      {creating && <AgentProfileDialog machines={choices} onClose={() => setCreating('')} onSave={async (profile) => {
        const session = await saveProfile(creating, profile)
        navigate(chatPath(profile.machine, session))
      }} />}
    </>
  )
}
