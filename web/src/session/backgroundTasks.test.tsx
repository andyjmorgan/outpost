import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import type { BackgroundTask, Item } from '../outpost/sessions'
import { elapsed, endedOnOlderHost, outputLines, outputPollDelay, taskStatus, taskView, type TaskStatus, type TaskView } from './backgroundTaskModel'
import { TaskDetails, TaskList, TaskStatusLabel } from './BackgroundTasks'

const command: BackgroundTask = { id: 'b1', kind: 'command', title: 'Build image', startedAt: '2026-12-06T10:00:00Z', output: 'step 9/9' }
const card = (status: Item['status'], exitCode?: number): Item => ({
  id: 'itm', type: 'command', turnId: 't', parentItemId: null, status, startedAt: '2026-12-06T10:00:00Z', endedAt: '2026-12-06T10:00:46Z',
  body: { command: 'docker build .', exitCode },
})

describe('what a task says it is', () => {
  it('reads a status it doesn’t know as an unknown outcome, never as running or done', () => {
    expect(['running', 'completed', 'failed', 'stopped', 'unknown', 'paused', undefined, null, ''].map(taskStatus)).toEqual([
      'running', 'completed', 'failed', 'stopped', 'unknown', 'unknown', 'running', 'running', 'running',
    ])
    const t = taskView({ ...command, status: 'paused' as BackgroundTask['status'], exitCode: 0 }, 'codex')
    expect(t.status).toBe('unknown')
    expect(renderToStaticMarkup(<TaskStatusLabel status={'paused' as TaskStatus} />)).toContain('Outcome unknown')
  })

  it('reads an older host’s task as running and stoppable, as that host offered', () => {
    const t = taskView(command, 'claude')
    expect([t.status, t.canStop, t.exitCode, t.command]).toEqual(['running', true, undefined, undefined])
  })

  it('never takes a task leaving an older host’s list as success', () => {
    expect(endedOnOlderHost(command, 'claude').status).toBe('unknown')
    expect(endedOnOlderHost(command, 'claude', card('running')).status).toBe('unknown')
    const failed = endedOnOlderHost(command, 'claude', card('failed', 1))
    expect([failed.status, failed.exitCode, failed.endedAt]).toEqual(['failed', 1, '2026-12-06T10:00:46Z'])
    expect(endedOnOlderHost(command, 'claude', card('interrupted')).status).toBe('stopped')
  })

  it('keeps the host’s outcome and exit code, and shows no time for an end it never heard of', () => {
    const t = taskView({ ...command, status: 'failed', exitCode: 0, endedAt: '2026-12-06T10:00:46Z', canStop: false }, 'codex')
    expect([t.status, t.exitCode, elapsed(t, 0)]).toEqual(['failed', 0, '46s'])
    expect(elapsed(taskView({ ...command, status: 'unknown' }, 'codex'), Date.now())).toBeUndefined()
  })
})

describe('output as a terminal left it', () => {
  it('drops colours and shows a redrawn line as it ended', () => {
    expect(outputLines('\x1b[32mok\x1b[0m pkg\r\nprogress 10%\rprogress 100%\n\x1b]0;title\x07done\n')).toEqual(['ok pkg', 'progress 100%', 'done'])
    expect(outputLines('')).toEqual([])
    expect(outputLines('no newline at the end')).toEqual(['no newline at the end'])
  })
})

const view = (over: Partial<TaskView>): TaskView => ({ ...taskView(command, 'claude'), command: 'docker build .', ...over })

describe('task details', () => {
  it('shows an exit code only when one was reported', () => {
    const failed = renderToStaticMarkup(<TaskDetails task={view({ status: 'failed', exitCode: 1, endedAt: '2026-12-06T10:00:46Z' })} />)
    expect(failed).toContain('Failed')
    expect(failed).toContain('Exit 1')
    const unknown = renderToStaticMarkup(<TaskDetails task={view({ status: 'unknown' })} />)
    expect(unknown).toContain('Outcome unknown')
    expect(unknown).toContain('no final result was received')
    expect(unknown).not.toContain('Exit ')
    expect(unknown).toContain('Final result unavailable')
  })

  it('offers stop only on a running task, and says when it can’t stop just that one', () => {
    const stoppable = renderToStaticMarkup(<TaskDetails task={view({})} onStop={() => {}} />)
    expect(stoppable).toMatch(/<button[^>]*aria-label="Stop Build image"(?![^>]*disabled)/)
    const alone = renderToStaticMarkup(<TaskDetails task={view({ canStop: false, stopNote: 'Not on this connection.' })} onStop={() => {}} />)
    expect(alone).toMatch(/<button[^>]*disabled=""[^>]*aria-label="Stop Build image"/)
    expect(alone).toContain('Not on this connection.')
    expect(renderToStaticMarkup(<TaskDetails task={view({ status: 'completed', exitCode: 0 })} onStop={() => {}} />)).not.toContain('Stop Build image')
  })

  it('says when only the latest line is known, from a host that keeps no output', () => {
    const html = renderToStaticMarkup(<TaskDetails task={view({ latest: 'step 9/9' })} />)
    expect(html).toContain('Only the latest line is available')
    expect(html).toContain('step 9/9')
  })

  it('lists running tasks apart from recent ones', () => {
    const html = renderToStaticMarkup(
      <TaskList running={[view({ id: 'a', title: 'Dev server' })]} finished={[view({ id: 'b', title: 'Tests', status: 'completed' })]} onSelect={() => {}} />,
    )
    expect(html.indexOf('Running')).toBeLessThan(html.indexOf('Dev server'))
    expect(html.indexOf('Recent')).toBeLessThan(html.indexOf('Tests'))
    expect(html.indexOf('Dev server')).toBeLessThan(html.indexOf('Recent'))
  })

  it('offers Stop on a running row the harness can stop alone, and nowhere else', () => {
    const list = (canSteer = true) =>
      renderToStaticMarkup(
        <TaskList
          running={[view({ id: 'a', title: 'Dev server' }), view({ id: 'g', title: 'Gemini build', canStop: false })]}
          finished={[view({ id: 'b', title: 'Tests', status: 'completed' })]}
          onSelect={() => {}}
          onStop={() => {}}
          canSteer={canSteer}
        />,
      )
    expect(list()).toMatch(/<button[^>]*aria-label="Stop Dev server"(?![^>]*disabled)/)
    expect(list()).not.toContain('Stop Gemini build')
    expect(list()).not.toContain('Stop Tests')
    expect(list(false)).toMatch(/<button[^>]*disabled=""[^>]*aria-label="Stop Dev server"/)
    expect(renderToStaticMarkup(<TaskList running={[view({ id: 'a', title: 'Dev server' })]} finished={[]} onSelect={() => {}} />)).not.toContain('Stop Dev server')
  })
})

describe('when output is asked for', () => {
  it('asks while details can be seen, ended or not, and never while they can’t', () => {
    expect(outputPollDelay('running', true)).toBe(2000)
    for (const status of ['completed', 'failed', 'stopped', 'unknown'] as const) expect(outputPollDelay(status, true)).toBe(5000)
    for (const status of ['running', 'completed', 'unknown'] as const) expect(outputPollDelay(status, false)).toBeUndefined()
  })

  it('bounds a long title, command and folder so the output and its controls stay in reach', () => {
    const script = Array.from({ length: 30 }, (_, i) => `echo step ${i}`).join('\n')
    const html = renderToStaticMarkup(<TaskDetails task={view({ title: script.slice(0, 512), command: script, cwd: '/deep'.repeat(60) })} />)
    expect(html.match(/<h3 class="([^"]*)"/)?.[1]).toContain('line-clamp-3')
    const meta = html.match(/<div class="([^"]*)" data-testid="task-meta"/)?.[1]
    expect(meta).toContain('max-h-[25dvh]')
    expect(meta).toContain('overflow-y-auto')
    expect(html.indexOf('data-testid="task-meta"')).toBeLessThan(html.indexOf('aria-label="Command"'))
    expect(html.indexOf('aria-label="Command"')).toBeLessThan(html.indexOf('/deep/deep'))
  })
})
