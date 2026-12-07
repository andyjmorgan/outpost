import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { Bot, EllipsisVertical, LoaderCircle, Pencil, Star, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { AgentProfileDialog, type AgentProfile } from '../agents/AgentProfileDialog'
import { chatPath, refusal } from '../outpost/sessions'
import { cancelWake, setAgentFavorite, deleteAgent, readProfile, saveProfile, readSchedule, saveSchedule } from '../agents/profiles'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { HarnessLabel, SessionIcon } from '../components/HarnessIcon'
import { ListCard, ListEmpty, ListRows } from '../components/ListCard'
import { PageAddButton, PageHeader } from '../components/PageHeader'
import { StatusPill } from '../components/StatusPill'
import { useActivity, type ActivityRow, type Activity } from '../session/activity'
import { sessionState } from '../session/SessionRow'
import { Button } from '../ui/components/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '../ui/components/dropdown-menu'

type Editor = {
  row: ActivityRow
  definition?: Awaited<ReturnType<typeof readProfile>>
  schedule?: Awaited<ReturnType<typeof readSchedule>>
}

export function AgentsPage() {
  const { rows, hosts, machines, loaded } = useActivity()
  const [creating, setCreating] = useState('')
  const [editor, setEditor] = useState<Editor>()
  const [opening, setOpening] = useState<string>()
  const openEditor = async (row: ActivityRow, host: Activity['hosts'][number]) => {
    setOpening(row.hostId + '/' + row.session.id)
    try {
      const [definition, schedule] = await Promise.all([
        host.manageAgents ? readProfile(row.hostId, row.session) : undefined,
        host.manageSchedules ? readSchedule(row.hostId, row.session.id) : undefined,
      ])
      setEditor({ row, definition, schedule })
    } catch (e) {
      toast.error(refusal(e))
    } finally {
      setOpening(undefined)
    }
  }
  const [deleting, setDeleting] = useState<{ row: ActivityRow; busy?: boolean; error?: string }>()
  const remove = async () => {
    if (!deleting) return
    setDeleting({ ...deleting, busy: true, error: undefined })
    try {
      await deleteAgent(deleting.row.hostId, deleting.row.session.id)
      setDeleting(undefined)
    } catch (e) {
      setDeleting({ ...deleting, busy: false, error: refusal(e) })
    }
  }
  const navigate = useNavigate()
  const choices = hosts.filter((host) => host.manageAgents).map((host) => ({ id: host.hostId, name: host.machine, gemini: host.gemini, geminiModes: host.geminiModes }))
  const agents = rows.filter((row) => row.session.agent).sort((a, b) => a.title.localeCompare(b.title))
  return (
    <>
      <PageHeader title="Agents" actions={<PageAddButton label="Add an agent" disabled={!choices.length || !!opening} onClick={() => setCreating(crypto.randomUUID())} />} />
      {!agents.length && <ListCard>
        <ListEmpty icon={Bot} title={!loaded ? 'Loading agents…' : choices.length ? 'No agents yet' : 'No available home machine'}
          hint={!loaded ? undefined : choices.length ? 'Add an agent to start its permanent chat.' : <Link to="/machines" className="underline underline-offset-2">Manage machines</Link>} />
      </ListCard>}
      {!!agents.length && <ListRows className="@container/agents -mx-2 divide-border/60 md:-mx-3">
          {agents.map((row) => {
            const { hostId, machine, title, session } = row
            const host = hosts.find((h) => h.hostId === hostId)
            const profile = session.agent!
            const status = sessionState(session)
            const canEdit = host?.manageAgents || host?.manageSchedules
            return (
              <div key={hostId + '/' + session.id} className="grid grid-cols-[minmax(0,1fr)_2.75rem] items-center pr-1 hover:bg-elevated focus-within:bg-elevated">
                <Link to={chatPath(hostId, session)} aria-label={`Open ${title}`}
                  aria-description={profile.favoritedAt ? 'Favorite' : undefined}
                  className="flex min-w-0 flex-1 items-center gap-3 py-3 pl-4 pr-2 focus-visible:-outline-offset-2 @min-[700px]/agents:min-h-[67px]">
                  <SessionIcon session={session} size="lg" working={status.live} count={session.backgroundTasks?.length} />
                  <span className="min-w-0 flex-1">
                    <span className="flex items-center gap-1 text-sm font-semibold">
                      <span className="truncate">{title}</span>
                      {profile.favoritedAt && <Star aria-hidden="true" className="size-2.5 shrink-0 fill-current text-muted-foreground" />}
                    </span>
                    <span className="block truncate text-xs text-muted-foreground">{profile.job}</span>
                    <span className="block truncate text-xs text-faint-foreground @min-[700px]/agents:hidden">{machine}</span>
                  </span>
                  <span className="hidden min-w-0 flex-1 truncate text-sm text-muted-foreground @min-[700px]/agents:block">{machine}</span>
                  <span className="hidden w-28 shrink-0 text-xs text-muted-foreground @min-[700px]/agents:block"><HarnessLabel harness={session.harness} /></span>
                  <span className="text-right @min-[700px]/agents:w-[72px] @min-[700px]/agents:text-left">
                    <StatusPill tone={status.tone} className={status.tone === 'muted' ? 'font-medium' : undefined}>{status.label}</StatusPill>
                  </span>
                </Link>
                {host && (canEdit || host.favoriteAgents || host.deleteAgents) && (
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <Button variant="ghost" size="icon" className="size-11 text-muted-foreground" aria-label={`Actions for ${title}`} disabled={!!opening || row.stale}>
                        {opening === hostId + '/' + session.id ? <LoaderCircle className="animate-spin" /> : <EllipsisVertical />}
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" className="[&_[role=menuitem]]:min-h-11">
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
                      {host.deleteAgents && <>
                        {(canEdit || host.favoriteAgents) && <DropdownMenuSeparator />}
                        <DropdownMenuItem className="text-danger [&_svg]:text-danger" onSelect={() => setDeleting({ row })}><Trash2 /> Delete</DropdownMenuItem>
                      </>}
                    </DropdownMenuContent>
                  </DropdownMenu>
                )}
              </div>
            )
          })}
      </ListRows>}
      {machines && (machines.total > machines.online || machines.unreachable > 0) && <p className="text-xs text-muted-foreground">Agents appear when their home machine is connected.</p>}
      {editor && <AgentProfileDialog profile={editor.definition?.profile} schedule={editor.schedule}
        machines={[{ id: editor.row.hostId, name: editor.row.machine, gemini: hosts.find((h) => h.hostId === editor.row.hostId)?.gemini, geminiModes: hosts.find((h) => h.hostId === editor.row.hostId)?.geminiModes }]} onClose={() => setEditor(undefined)}
        onDelete={hosts.find((h) => h.hostId === editor.row.hostId)?.deleteAgents ? () => { setDeleting({ row: editor.row }); setEditor(undefined) } : undefined}
        onSave={async (draft, schedule, removedWakes = []) => {
          const { row, definition } = editor
          let profileSaved = false
          if (definition && (Object.keys(definition.profile) as (keyof AgentProfile)[]).some((key) => draft[key] !== definition.profile[key])) {
            const effort = draft.effort !== definition.profile.effort ? draft.effort : undefined
            const result = await saveProfile(row.session.id, { ...draft, effort }, definition.revision)
            setEditor({ ...editor, definition: { profile: draft, revision: result.agent!.revision } })
            profileSaved = true
          }
          if (editor.schedule && (schedule !== undefined || removedWakes.length)) {
            try {
              if (schedule !== undefined) await saveSchedule(row.hostId, row.session.id, schedule, editor.schedule.revision)
              for (const id of removedWakes) await cancelWake(row.hostId, row.session.id, id)
            } catch (e) {
              if (profileSaved) throw new Error(`Profile saved. Schedule: ${refusal(e)}`)
              throw e
            }
          }
          setEditor(undefined)
        }} />}
      <ConfirmDialog open={!!deleting} title={`Delete ${deleting?.row.title ?? 'this agent'}?`}
        description="Its profile, standing prompt, schedule and permanent chat are removed from the machine for good. Files it changed stay as they are."
        busy={deleting?.busy} error={deleting?.error} onCancel={() => !deleting?.busy && setDeleting(undefined)} onConfirm={() => void remove()} />
      {creating && <AgentProfileDialog machines={choices} onClose={() => setCreating('')} onSave={async (profile) => {
        const session = await saveProfile(creating, profile)
        navigate(chatPath(profile.machine, session))
      }} />}
    </>
  )
}
