import { useEffect, useState } from 'react'
import { useLocation } from 'react-router-dom'
import { toast } from 'sonner'
import { LogOut } from 'lucide-react'
import { deleteAccount, isDev, logout, me } from '../auth'
import { cn, initials } from '../lib'
import { Button } from '../ui/components/button'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { FormSection } from '../components/FormField'
import { PageHeader } from '../components/PageHeader'
import { Pick, Row, Switch } from '../components/SettingsList'
import { confirmShapes, getPreferences, savePreferences, sharesShapes, usePreferences, type Preferences } from '../preferences'
import { connect, listRelayHosts, offeredHarnesses } from '../outpost/hosts'
import { harnessName } from '../components/HarnessIcon'
import { AgentPick } from '../components/AgentPick'
import { applyTidy, RETENTION_DAYS, tidyOf } from '../outpost/tidy'
import { setTheme, useTheme, type Theme } from '../theme'
import { McpAccess } from './McpAccess'
import { GitHubConnect } from './GitHubConnect'
import { Feature, featureOptions, setFeatureOption, useFeature, type FeatureOption } from '../features'
import { allowDesktopNotices, isDesktop } from '../desktop'
import { desktopNoticesOn, setDesktopNotices } from '../session/desktopNotice'
import { useActivity } from '../session/activity'
import { delegateFromMenu, delegateMenu } from '../session/questionDelegate'

const MODES: [Preferences['defaultMode'], string][] = [
  ['full-access', 'Full access'],
  ['auto', 'Auto'],
  ['accept-edits', 'Accept edits'],
  ['ask', 'Ask'],
]
const RETENTION: [string, string][] = RETENTION_DAYS.map((d) => [String(d), d === 0 ? 'Never' : `After ${d} days`])

/** Sends the account's session retention to every machine online now; the rest take it when next opened. */
async function applyRetentionEverywhere() {
  const want = tidyOf(getPreferences())
  if (!want) return
  const hosts = await listRelayHosts()
  await Promise.allSettled(hosts.filter((h) => h.online).map(async (h) => applyTidy(await connect(h.hostId), want)))
}

type DefaultAgent = NonNullable<Preferences['defaultHarness']>

/** What the default agent may be: the most headroom, then every harness offered for new work. */
export function agentOptions(grok: boolean, openCode = false, pi = false): [DefaultAgent, string][] {
  return [['lowest-usage', 'Most headroom'], ...offeredHarnesses(grok, openCode, pi).map((h): [DefaultAgent, string] => [h, harnessName(h)])]
}

/**
 * The default agent as shown: what was saved, or nothing saved is Claude Code. One no longer
 * offered (Grok with its switch off) shows as the most headroom, which is what new sessions get.
 */
export function shownAgent(saved: Preferences['defaultHarness'], options: [DefaultAgent, string][]): DefaultAgent {
  const agent = saved ?? 'claude'
  return options.some(([id]) => id === agent) ? agent : 'lowest-usage'
}

function Toggle({ on, onChange, title, hint }: { on: boolean; onChange: (on: boolean) => void; title: string; hint?: string }) {
  return (
    <Row label={title} hint={hint}>
      <Switch label={title} on={on} onChange={onChange} />
    </Row>
  )
}

// System notifications, in the desktop app only. The switch belongs to this computer, not the
// account: a laptop and a desk machine can differ.
function DesktopNotifications() {
  const [on, setOn] = useState(desktopNoticesOn)
  // Unknown until asked; the system may refuse the app whatever the switch says.
  const [allowed, setAllowed] = useState<boolean>()
  useEffect(() => {
    if (!on) return
    let current = true
    void allowDesktopNotices().then((ok) => current && setAllowed(ok))
    return () => {
      current = false
    }
  }, [on])
  const hint = on && allowed === false
    ? 'This computer is not letting Outpost show notifications. Allow them in its notification settings.'
    : 'When a session needs an answer and you are at this computer but not in Outpost. Your phone is alerted as well.'
  return (
    <FormSection title="Notifications">
      <div className={CARD}>
        <Toggle
          on={on}
          onChange={(next) => {
            setDesktopNotices(next)
            setOn(next)
          }}
          title="Notify me on this computer"
          hint={hint}
        />
      </div>
    </FormSection>
  )
}

// The one named agent that may decide a question for the person, once they hand it one from
// Inbox. Kept with the account as the agent's machine and chat, never its name.
export function QuestionDelegate({ choice, save }: { choice: Preferences['questionDelegate']; save: (patch: Partial<Preferences>) => void }) {
  const { rows, loaded } = useActivity()
  const { value, options } = delegateMenu(choice, rows, loaded)
  const title = 'Agent that may decide for you'
  return (
    <FormSection id="inbox" title="Inbox">
      <div className={CARD}>
        <Row label={title} hint="A question in Inbox gets a button to hand it to this agent. It decides only the questions you hand it, and its answers are marked as its own.">
          <Pick label={title} value={value} onChange={(v) => save({ questionDelegate: delegateFromMenu(v) })} options={options} />
        </Row>
      </div>
    </FormSection>
  )
}

const CARD = 'divide-y divide-border rounded-xl border border-border bg-card'

// Per-user switches: work in progress this person can opt in to, or out of. Hidden when the
// server offers none. A changed switch says so and can go back to its default.
function Labs() {
  const [options, setOptions] = useState<FeatureOption[]>()
  useEffect(() => {
    let current = true
    featureOptions().then((o) => current && setOptions(o)).catch(() => {})
    return () => {
      current = false
    }
  }, [])
  if (!options?.length) return null
  const change = (o: FeatureOption, on: boolean | null) => {
    const next = on ?? o.enabledByDefault
    setOptions((all) => all?.map((x) => (x.name === o.name ? { ...x, on: next, choice: on ?? undefined } : x)))
    setFeatureOption(o.name, on)
      .then((fresh) => {
        setOptions(fresh)
        if (o.reload && next !== o.on) {
          toast(`${o.label || o.name} is ${next ? 'on' : 'off'}`, {
            description: 'Reload to see the change.',
            action: { label: 'Reload', onClick: () => location.reload() },
          })
        }
      })
      .catch(() => {
        toast.error('That could not be saved.')
        featureOptions().then(setOptions).catch(() => {})
      })
  }
  return (
    <FormSection id="labs" title="Labs">
      <p className="text-[11.5px] leading-4 text-faint-foreground">
        Features still being built. They may change or go away. Your choices apply on every device.
      </p>
      <div className={CARD}>
        {options.map((o) => (
          <Row
            key={o.name}
            label={
              <>
                {o.label || o.name}
                {o.reload && <span className="rounded-md bg-elevated px-1.5 py-px font-mono text-[10px] text-muted-foreground">reload</span>}
              </>
            }
            hint={
              (o.description || o.choice !== undefined) && (
                <>
                  {o.description}
                  {o.choice !== undefined && (
                    <>
                      {o.description && ' '}
                      <span>{o.enabledByDefault ? 'On' : 'Off'} by default. </span>
                      <button
                        type="button"
                        className="underline decoration-accent/60 underline-offset-[3px] hover:text-accent"
                        onClick={() => change(o, null)}
                      >
                        Reset
                      </button>
                    </>
                  )}
                </>
              )
            }
          >
            <Switch label={o.label || o.name} on={o.on} onChange={(on) => change(o, on)} />
          </Row>
        ))}
      </div>
    </FormSection>
  )
}

export function PreferencesPage() {
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [deleteError, setDeleteError] = useState('')
  const removeAccount = async () => {
    setDeleting(true)
    setDeleteError('')
    try {
      await deleteAccount()
    } catch (e) {
      setDeleteError(e instanceof Error ? e.message : 'Account deletion failed.')
      setDeleting(false)
    }
  }
  const account = me()
  const prefs = usePreferences()
  const grokOffered = useFeature('grok')
  const openCodeOffered = useFeature('opencode')
  const piOffered = useFeature('pi')
  const agents = agentOptions(grokOffered, openCodeOffered, piOffered)
  const agent = shownAgent(prefs.defaultHarness, agents)
  const mode = useTheme()
  const save = (patch: Partial<Preferences>) => savePreferences(patch).catch(() => toast.error('That could not be saved.'))
  // A link from a refusal (/preferences#device-security) opens at that setting, once its
  // section has rendered.
  const { hash } = useLocation()
  useEffect(() => {
    const id = decodeURIComponent(hash.slice(1))
    if (!id) return
    // Sections above it fill in as they load and push it down: keep it in view for a moment.
    let tries = 0
    let found = 0
    const timer = setInterval(() => {
      const el = document.getElementById(id)
      if (el) {
        el.scrollIntoView({ block: 'start' })
        found++
      }
      if (found >= 15 || ++tries > 60) clearInterval(timer)
    }, 100)
    const stop = () => clearInterval(timer) // the person scrolls: leave the page where they put it
    window.addEventListener('wheel', stop, { once: true })
    window.addEventListener('touchmove', stop, { once: true })
    return () => {
      clearInterval(timer)
      window.removeEventListener('wheel', stop)
      window.removeEventListener('touchmove', stop)
    }
  }, [hash])

  return (
    <div className="mx-auto max-w-2xl space-y-6">
      <PageHeader title="Preferences" />
      <FormSection title="Account">
        <div className="flex items-center gap-3 rounded-xl border border-border bg-card px-4 py-3">
          <span aria-hidden className="grid size-8 shrink-0 place-items-center rounded-full bg-elevated text-xs font-semibold">{initials(account?.name, account?.email)}</span>
          <div className="min-w-0 flex-1">
            <p className="break-words text-sm font-medium">{account?.name ?? account?.email ?? 'Signed in'}</p>
            {isDev() ? <p className="text-xs text-muted-foreground">Development server, no sign-in</p>
              : account?.name && account.email && <p className="break-all text-xs text-muted-foreground">{account.email}</p>}
          </div>
          {!isDev() && <Button size="sm" onClick={logout}><LogOut /> Sign out</Button>}
        </div>
        {!isDev() && <>
          <Button size="sm" variant="danger" onClick={() => { setDeleteError(''); setConfirmDelete(true) }}>Delete account</Button>
          <ConfirmDialog
            open={confirmDelete}
            title="Delete account?"
            description="Your account, its devices and its GitHub link are removed, and you are signed out everywhere. This cannot be undone. Sessions stay on your machines."
            confirmLabel="Delete account"
            busy={deleting}
            error={deleteError}
            onCancel={() => setConfirmDelete(false)}
            onConfirm={() => void removeAccount()}
          />
        </>}
      </FormSection>
      <FormSection title="Theme">
        <div className={CARD}>
          <Row label="Mode" hint="Light or dark is kept in this browser only.">
            <Pick label="Light or dark" value={mode} onChange={(v) => setTheme(v as Theme)} options={[['dark', 'Dark'], ['light', 'Light']]} />
          </Row>
        </div>
      </FormSection>
      <FormSection title="New sessions start with">
        <div className={CARD}>
          <Row label="Permissions">
            <Pick label="Default permissions" value={prefs.defaultMode} onChange={(v) => save({ defaultMode: v as Preferences['defaultMode'] })} options={MODES} />
          </Row>
          <Row label="Agent" hint={agent === 'lowest-usage' && 'Optimize subscription usage.'}>
            <AgentPick label="Default agent" value={agent} onChange={(v) => save({ defaultHarness: v })} options={agents} />
          </Row>
        </div>
      </FormSection>
      <FormSection title="Conversations">
        <div className={CARD}>
          <Toggle on={prefs.quiet !== false} onChange={(on) => save({ quiet: on })} title="Quiet mode" hint="One line for each stretch of work. Open it for the steps." />
          <Toggle on={prefs.workPhrases !== false} onChange={(on) => save({ workPhrases: on })} title="Spicy status messages" />
          <Toggle on={prefs.wireDebug === true} onChange={(on) => save({ wireDebug: on })} title="Show wire debug view" hint="Inspect messages to and from the CLI in the session’s Debug tab. Capture lasts while the session is open." />
          <Row label="While the agent works" hint={prefs.followUp === 'queue' ? 'A message waits for the turn to end. Its menu can send it now or take it back.' : 'A message goes into the turn under way, read at the agent\'s next step.'}>
            <Pick label="Messages sent while the agent works" value={prefs.followUp === 'queue' ? 'queue' : 'steer'} onChange={(v) => save({ followUp: v as Preferences['followUp'] })} options={[['steer', 'Steer it in'], ['queue', 'Queue for after']]} />
          </Row>
        </div>
      </FormSection>
      <FormSection title="Completed sessions">
        <div className={CARD}>
          <Row label="Delete" hint="Their own clean worktrees go with them. Branches and commits are kept.">
            <Pick
              label="Delete completed sessions"
              value={String(RETENTION_DAYS.find((d) => d === prefs.sessionRetentionDays) ?? 0)}
              onChange={(v) => void savePreferences({ sessionRetentionDays: Number(v) }).then(applyRetentionEverywhere, () => toast.error('That could not be saved.')).catch(() => {})}
              options={RETENTION}
            />
          </Row>
        </div>
      </FormSection>
      <Feature flag="inbox">
        <QuestionDelegate choice={prefs.questionDelegate} save={save} />
      </Feature>
      {isDesktop && <DesktopNotifications />}
      <Feature flag="github">
        <GitHubConnect />
      </Feature>
      <McpAccess />
      <Labs />
      <FormSection title="Help improve Outpost">
        <div className={CARD}>
          <Toggle
            on={sharesShapes(prefs)}
            onChange={(on) => {
              confirmShapes(on)
              void save({ shapeTelemetry: on })
            }}
            title="Report messages Outpost cannot show"
            hint="Field names and types only, never what was said."
          />
        </div>
      </FormSection>
    </div>
  )
}
