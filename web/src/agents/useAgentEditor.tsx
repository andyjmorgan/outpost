import { namedScheduleClient, type NamedSchedule, type NamedScheduleClient } from './namedSchedules'
import { useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { AgentProfileDialog, type AgentProfile } from './AgentProfileDialog'
import { deleteAgent, readProfile, readSchedule, saveProfile, saveSchedule, ProfileSaveError } from './profiles'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { refusal } from '../outpost/sessions'
import type { Activity, ActivityRow } from '../session/activity'
import { rowKey } from '../session/rowKey'

type Host = Activity['hosts'][number]
type Editor = {
  row: ActivityRow
  host: Host
  tab?: 'Profile' | 'Schedule' | 'Triggers'
  definition?: Awaited<ReturnType<typeof readProfile>>
  namedSchedules?: { initial: NamedSchedule[]; client: NamedScheduleClient; selectedId?: string }
  schedule?: Awaited<ReturnType<typeof readSchedule>>
}

/** Whether a machine lets this browser edit an agent's profile or schedule. */
export const canEditAgent = (host?: Host) => !!(host?.manageAgents || host?.manageSchedules)

/** A machine as the agent dialog offers it: its name, and what its Gemini and Grok can do. */
export const machineChoice = (host: Host) => ({ id: host.hostId, home: host.agentHome, name: host.machine, gemini: host.gemini, geminiModes: host.geminiModes, grok: host.grok, grokModes: host.grokModes, openCodeModes: host.openCodeModes, piModes: host.piModes })

/**
 * Editing and deleting a named agent: `edit` reads its profile and schedule and opens the dialog,
 * `remove` asks before deleting it, and `dialogs` renders both. `onDeleted` runs once it is gone,
 * `onSaved` once an edit is saved.
 */
export function useAgentEditor(onDeleted?: (row: ActivityRow) => void, onSaved?: (row: ActivityRow) => void) {
  const [editor, setEditor] = useState<Editor>()
  const [opening, setOpening] = useState<string>()
  const [deleting, setDeleting] = useState<{ row: ActivityRow; busy?: boolean; error?: string }>()

  const edit = async (row: ActivityRow, host: Host, tab?: Editor['tab'], scheduleId?: string) => {
    setOpening(rowKey(row))
    try {
      const client = host.multiSchedules ? namedScheduleClient(row.hostId, row.session.id) : undefined
      const [definition, schedule, named] = await Promise.all([
        host.manageAgents ? readProfile(row.hostId, row.session) : undefined,
        !client && host.manageSchedules && !row.session.agent?.pendingTimers ? readSchedule(row.hostId, row.session.id) : undefined,
        client && !row.session.agent?.pendingTimers ? client.list() : undefined,
      ])
      setEditor({ row, host, tab, definition, schedule: named ? { schedule: null, revision: '' } : schedule, namedSchedules: named && client ? { initial: named, client, selectedId: scheduleId } : undefined })
    } catch (e) {
      toast.error(refusal(e))
    } finally {
      setOpening(undefined)
    }
  }

  const confirmDelete = async () => {
    if (!deleting) return
    setDeleting({ ...deleting, busy: true, error: undefined })
    try {
      await deleteAgent(deleting.row.hostId, deleting.row.session.id)
      setDeleting(undefined)
      onDeleted?.(deleting.row)
    } catch (e) {
      setDeleting({ ...deleting, busy: false, error: refusal(e) })
    }
  }

  const dialogs: ReactNode = (
    <>
      {editor && <AgentProfileDialog profile={editor.definition?.profile} schedule={editor.schedule} namedSchedules={editor.namedSchedules} initialTab={editor.tab}
        machines={[machineChoice(editor.host)]} offerCompact={!!editor.host.compactSchedules} offerPause={!!editor.host.pauseSchedules}
        onClose={() => { onSaved?.(editor.row); setEditor(undefined) }}
        onDelete={editor.host.deleteAgents ? async () => {
          await deleteAgent(editor.row.hostId, editor.row.session.id)
          setEditor(undefined)
          onDeleted?.(editor.row)
        } : undefined}
        onSave={async draft => {
          const { row, definition } = editor
          if (!definition) return
          if ((Object.keys(draft) as (keyof AgentProfile)[]).some(key => draft[key] !== definition.profile[key])) {
            const effort = draft.effort !== definition.profile.effort ? draft.effort : undefined
            try {
              const result = await saveProfile(row.session.id, { ...draft, effort }, definition.revision)
              setEditor(current => current ? { ...current, definition: { profile: draft, revision: result.agent!.revision } } : current)
            } catch (error) {
              if (error instanceof ProfileSaveError) {
                setEditor(current => current ? { ...current, definition: { profile: error.profile, revision: error.revision ?? definition.revision } } : current)
                onSaved?.(row)
              }
              throw error
            }
          }
          onSaved?.(row)
        }}
        onSaveSchedule={async schedule => {
          const { row } = editor
          if (!editor.schedule) throw new Error('Schedules are unavailable on this machine.')
          const saved = await saveSchedule(row.hostId, row.session.id, schedule, editor.schedule.revision)
          setEditor(current => current ? { ...current, schedule: saved } : current)
          onSaved?.(row)
          return saved
        }} />}

      <ConfirmDialog open={!!deleting} title={`Delete ${deleting?.row.title ?? 'this agent'}?`}
        description="Its profile, standing prompt, schedule and permanent chat are removed from the machine for good. Files it changed stay as they are."
        busy={deleting?.busy} error={deleting?.error} onCancel={() => !deleting?.busy && setDeleting(undefined)} onConfirm={() => void confirmDelete()} />
    </>
  )

  return { edit, remove: (row: ActivityRow) => setDeleting({ row }), opening, dialogs }
}
