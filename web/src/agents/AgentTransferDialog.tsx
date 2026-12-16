import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import type { PendingAgentTimers } from '@wire/hostWire'
import { scheduleSummary } from './namedSchedules'
import { Pick, Row } from '../components/SettingsList'
import { Callout } from '../components/Callout'
import { Button } from '../ui/components/button'
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { connect } from '../outpost/hosts'
import { MAX_TRANSFER } from '../outpost/fileTransfer'
import { refusal } from '../outpost/sessions'
import type { Activity, ActivityRow } from '../session/activity'
import { AgentFolder } from './AgentFolder'
import { downloadAgent, moveAgent, restoreAgent } from './transfers'

export type AgentTransfer = { kind: 'backup' | 'move' | 'timers'; row: ActivityRow } | { kind: 'restore' }

export function AgentTransferDialog({ action, hosts, close }: {
  action: AgentTransfer; hosts: Activity['hosts']; close: () => void
}) {
  const { kind } = action
  const row = action.kind === 'restore' ? undefined : action.row
  const targets = hosts.filter(h => h.agentTransfers && h.hostId !== row?.hostId)
  const [machine, setMachine] = useState(targets[0]?.hostId ?? '')
  const target = targets.find(h => h.hostId === machine)
  const [cwd, setCwd] = useState('')
  const [file, setFile] = useState<File>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const needsMachine = kind === 'move' || kind === 'restore'
  const title = { move: 'Move agent', backup: 'Back up agent', restore: 'Restore agent', timers: 'Restore timers' }[kind]
  const label = { move: 'Move', backup: 'Save ZIP', restore: 'Restore', timers: 'Restore' }[kind]

  const [timers, setTimers] = useState<PendingAgentTimers>()
  const previewSupported = hosts.find(h => h.hostId === row?.hostId)?.multiSchedules
  useEffect(() => {
    if (kind !== 'timers' || !row || !previewSupported) return
    let live = true
    void connect(row.hostId).then(c => c.call('agents.pendingTimers', { id: row.session.id })).then(value => { if (live) setTimers(value) }).catch(e => { if (live) setError(refusal(e)) })
    return () => { live = false }
  }, [kind, row?.hostId, row?.session.id, previewSupported])

  const run = async (discard = false) => {
    setBusy(true)
    setError('')
    try {
      if (action.kind === 'restore') {
        if (!file || file.size > MAX_TRANSFER) throw new Error('Choose a ZIP file up to 64 MiB.')
        await restoreAgent(await connect(machine), new Uint8Array(await file.arrayBuffer()), cwd)
        toast.success('Agent restored. Check its menu for any timers to restore.')
      } else {
        const { session, hostId, title } = action.row
        const conn = await connect(hostId)
        if (kind === 'backup') {
          await downloadAgent(conn, session.id, title, session.agent!.revision)
        } else if (kind === 'move') {
          await moveAgent(conn, await connect(machine), session.id, cwd, session.agent!.revision)
          toast.success(`${title} moved to ${target?.machine}.`)
        } else {
          await conn.call('agents.applyTimers', { id: session.id, revision: session.agent!.revision, discard }, 60_000)
          toast.success(discard ? 'Timers discarded.' : 'Timers restored.')
        }
      }
      close()
    } catch (e) {
      setError(refusal(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open onOpenChange={open => !open && !busy && close()}>
      <DialogContent className="max-w-md" aria-describedby={undefined}>
        <DialogHeader><DialogTitle>{title}</DialogTitle></DialogHeader>
        <DialogBody inert={busy}>
          <div className="divide-y divide-border rounded-xl border border-border">
            {row && <Row label="Agent"><span className="truncate">{row.title}</span></Row>}
            {row && <Row label={kind === 'move' ? 'From' : 'Machine'}><span className="truncate">{row.machine}</span></Row>}
            {kind === 'restore' && <Row label="Backup">
              <input aria-label="Backup ZIP" type="file" accept=".zip,application/zip" className="min-w-0 text-xs file:mr-2 file:cursor-pointer file:text-foreground"
                onChange={event => setFile(event.target.files?.[0])} />
            </Row>}
            {needsMachine && <>
              <Row label="Destination">
                <Pick label="Destination" value={machine} options={targets.map(h => [h.hostId, h.machine])}
                  onChange={id => { setMachine(id); setCwd('') }} />
              </Row>
              {target && <AgentFolder key={target.hostId} hostId={target.hostId} machine={target.machine} home={target.agentHome ?? '/'} value={cwd} onChange={setCwd} />}
            </>}
          </div>
          <div className="space-y-2 text-[13px] text-muted-foreground">
            {kind === 'backup' && <p>The ZIP contains the profile, prompt, Outpost chat and timers. It’s unencrypted and may contain private messages or tool output. Keep it somewhere secure.</p>}
            {kind === 'move' && <p>Outpost removes the original after verifying the copy. Schedules and future wakes run with your authorization on the destination. Paused schedules stay paused.</p>}
            {kind === 'restore' && <p>Only restore a ZIP you trust. It sets the prompt and permissions. Review the agent before restoring timers from its menu.</p>}
            {kind === 'timers' && <p>Restore the saved schedules, future wakes and reminder under your account. Paused schedules stay paused. Check that the original agent is no longer running them.</p>}
            {needsMachine && <p>The Outpost chat moves with the agent. The CLI starts fresh. Prepare the folder and sign in on the destination first.</p>}
            {kind !== 'timers' && <p>Project files, attachments and CLI sign-ins stay on the original machine.</p>}
          </div>
          {kind === 'timers' && previewSupported && <div className="space-y-2 text-[13px]">
            {!timers && <p>Loading saved timers…</p>}
            {timers?.schedule && <div className="border-t border-border pt-2"><strong>Schedule</strong><p>{scheduleSummary({ ...timers.schedule, name: 'Schedule', whenDue: 'wait' })}{timers.schedule.paused ? ' · Paused' : ''}</p><p className="whitespace-pre-wrap break-words">{timers.schedule.task || 'Standing instructions'}</p></div>}
            {timers?.schedules?.map(schedule => <div key={schedule.id} className="border-t border-border pt-2"><strong>{schedule.spec.name}</strong><p>{scheduleSummary(schedule.spec)} · {schedule.spec.whenDue === 'skip' ? 'Skip if busy' : 'Wait'}{schedule.spec.paused ? ' · Paused' : ''}</p><p className="whitespace-pre-wrap break-words">{schedule.spec.task || 'Standing instructions'}</p></div>)}
            {timers?.wakes?.map(wake => <div key={wake.id} className="border-t border-border pt-2"><strong>Wake · {new Date(wake.at).toLocaleString()}</strong><p className="whitespace-pre-wrap break-words">{wake.message || 'Wake agent'}</p></div>)}
            {timers?.reminder && <p>Reminder · {new Date(timers.reminder.at).toLocaleString()}</p>}
          </div>}
          {needsMachine && !target && <Callout tone="warning">Connect another machine with an updated Outpost host.</Callout>}
          {error && <Callout tone="danger">{error}</Callout>}
        </DialogBody>
        <DialogFooter>
          {kind === 'timers' && <Button variant="danger" className="mr-auto" disabled={busy} onClick={() => void run(true)}>Discard</Button>}
          <Button variant="ghost" disabled={busy} onClick={close}>Cancel</Button>
          <Button variant="primary" disabled={busy || (kind === 'timers' && previewSupported && !timers) || (needsMachine && !target) || (kind === 'restore' && !file)} onClick={() => void run()}>
            {busy ? 'Working…' : label}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
