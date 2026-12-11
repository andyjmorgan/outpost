import { useState, type ReactNode } from 'react'
import { useFeature } from '../features'
import { toast } from 'sonner'
import { AgentProfileDialog, type AgentProfile } from './AgentProfileDialog'
import { cancelWake, deleteAgent, readProfile, readSchedule, saveProfile, saveSchedule } from './profiles'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { refusal } from '../outpost/sessions'
import type { Activity, ActivityRow } from '../session/activity'
import { rowKey } from '../session/rowKey'

type Host = Activity['hosts'][number]
type Editor = {
  row: ActivityRow
  host: Host
  tab?: 'Profile' | 'Schedule'
  definition?: Awaited<ReturnType<typeof readProfile>>
  schedule?: Awaited<ReturnType<typeof readSchedule>>
}

/** Whether a machine lets this browser edit an agent's profile or schedule. */
export const canEditAgent = (host?: Host) => !!(host?.manageAgents || host?.manageSchedules)

/** A machine as the agent dialog offers it: its name, and what its Gemini and Grok can do. */
export const machineChoice = (host: Host) => ({ id: host.hostId, name: host.machine, gemini: host.gemini, geminiModes: host.geminiModes, grok: host.grok, grokModes: host.grokModes, openCodeModes: host.openCodeModes, piModes: host.piModes })

/**
 * Editing and deleting a named agent: `edit` reads its profile and schedule and opens the dialog,
 * `remove` asks before deleting it, and `dialogs` renders both. `onDeleted` runs once it is gone,
 * `onSaved` once an edit is saved.
 */
export function useAgentEditor(onDeleted?: (row: ActivityRow) => void, onSaved?: (row: ActivityRow) => void) {
  const [editor, setEditor] = useState<Editor>()
  const [opening, setOpening] = useState<string>()
  const [deleting, setDeleting] = useState<{ row: ActivityRow; busy?: boolean; error?: string }>()
  const warmCompaction = useFeature('warm_compaction')

  const edit = async (row: ActivityRow, host: Host, tab?: Editor['tab']) => {
    setOpening(rowKey(row))
    try {
      const [definition, schedule] = await Promise.all([
        host.manageAgents ? readProfile(row.hostId, row.session) : undefined,
        host.manageSchedules ? readSchedule(row.hostId, row.session.id) : undefined,
      ])
      setEditor({ row, host, tab, definition, schedule })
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
      {editor && <AgentProfileDialog profile={editor.definition?.profile} schedule={editor.schedule} initialTab={editor.tab}
        machines={[machineChoice(editor.host)]} offerCompact={warmCompaction && !!editor.host.compactSchedules}
        onClose={() => setEditor(undefined)}
        onDelete={editor.host.deleteAgents ? () => { setDeleting({ row: editor.row }); setEditor(undefined) } : undefined}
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
            // Editing a paused schedule keeps it paused; the switch on the Triggers page resumes it.
            if (schedule && editor.schedule.schedule?.paused) schedule = { ...schedule, paused: true }
            try {
              if (schedule !== undefined) await saveSchedule(row.hostId, row.session.id, schedule, editor.schedule.revision)
              for (const id of removedWakes) await cancelWake(row.hostId, row.session.id, id)
            } catch (e) {
              if (profileSaved) throw new Error(`Profile saved. Schedule: ${refusal(e)}`)
              throw e
            }
          }
          setEditor(undefined)
          onSaved?.(row)
        }} />}
      <ConfirmDialog open={!!deleting} title={`Delete ${deleting?.row.title ?? 'this agent'}?`}
        description="Its profile, standing prompt, schedule and permanent chat are removed from the machine for good. Files it changed stay as they are."
        busy={deleting?.busy} error={deleting?.error} onCancel={() => !deleting?.busy && setDeleting(undefined)} onConfirm={() => void confirmDelete()} />
    </>
  )

  return { edit, remove: (row: ActivityRow) => setDeleting({ row }), opening, dialogs }
}
