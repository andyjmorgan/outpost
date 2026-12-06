import type { TaskView } from '../session/backgroundTaskModel'

// Sample background commands for the gallery, drawn with the same components as a session.
// Times are relative to when the gallery opens. Gemini is a compatibility example only:
// Outpost has no Gemini adapter, and its ACP connection can't stop one task alone.
export type TaskSample = Omit<TaskView, 'startedAt' | 'endedAt'> & {
  /** Seconds before the gallery opened that it started, and how long it ran (when it ended). */
  ago: number
  ran?: number
  output: string[]
  outputTruncated?: boolean
  nextOutput?: string[]
}

// Codex names a terminal by its command, and the host keeps 512 bytes of a title: a long script
// is its own title, from a deep folder.
const SOAK = [
  'set -euo pipefail',
  'for shard in 1 2 3 4 5 6; do',
  '  OUTPOST_E2E_SHARD="$shard/6" OUTPOST_E2E_MUX=1 node web/tests/e2e.mjs chromium --grep "background tasks|reconnect|stop" --retries 2 --reporter line 2>&1 | tee "/tmp/outpost-soak/shard-$shard.log"',
  '  grep -E "^(  FAIL|  ok )" "/tmp/outpost-soak/shard-$shard.log" | sort | uniq -c | sort -rn | head -20',
  'done',
  'go test -race -count=3 ./internal/host/session ./internal/host/harness/codex ./internal/host/harness/claudecode 2>&1 | tee /tmp/outpost-soak/race.log',
].join('\n')

export const backgroundTaskSamples: TaskSample[] = [
  {
    id: 'b7f2c91', harness: 'claude', title: 'Run browser checks', status: 'running', canStop: true, ago: 134,
    cwd: '/workspace/outpost/web', command: 'npx playwright test --project=chromium',
    output: [
      'Running 24 tests using 4 workers', '',
      '  ✓  1  session opens its conversation                 1.2s',
      '  ✓  2  command output preserves line breaks           0.8s',
      '  ✓  3  approval stays visible above the composer      1.4s',
      '  ✓  4  background task opens its details              0.9s',
      '  ✓  5  completed tasks retain their output            1.1s',
      '  ✓  6  stop targets only the selected task            1.7s',
      '  ✓  7  copy includes the complete available log       0.6s',
      '  ✓  8  task details fit a phone                      1.3s', '',
      '  …  checking reconnect while a command is running',
    ],
    nextOutput: [
      '  ✓  9  reconnect restores the running task            2.4s',
      '  ✓ 10  failed task shows its exit code                0.7s',
      '  ✓ 11  output follows the latest line                0.8s',
      '  …  checking keyboard navigation in task details',
    ],
  },
  {
    id: '42', harness: 'codex', title: 'Web development server', status: 'running', canStop: true, ago: 483,
    cwd: '/workspace/outpost/web', command: 'npm run dev -- --host 127.0.0.1',
    output: [
      '> outpost-web dev', '> vite --host 127.0.0.1', '',
      '  VITE v8.4.0  ready in 412 ms', '',
      '  ➜  Local:   http://127.0.0.1:5173/', '',
      '14:28:42 [vite] hmr update /src/session/Agents.tsx',
      '14:30:16 [vite] hmr update /src/session/BackgroundTasks.tsx',
      '14:32:05 [vite] page reload src/outpost/sessions.ts',
      '14:34:12 [vite] hmr update /src/session/BackgroundTasks.tsx',
    ],
    nextOutput: ['14:34:23 [vite] hmr update /src/session/BackgroundTasks.tsx', '14:34:24 [vite] updated in 38 ms'],
  },
  {
    id: '58', harness: 'codex', title: new TextDecoder().decode(new TextEncoder().encode(SOAK).slice(0, 512)).replace(/\uFFFD$/, ''), status: 'running', canStop: true, ago: 95,
    cwd: '/home/build/src/github.com/example-org/outpost-monorepo/.claude/worktrees/background-task-details-with-a-very-long-branch-name/internal/host/harness/codex/testdata',
    command: SOAK,
    output: ['shard 1/6', '  ok   chromium  a background task opens its details', '  ok   chromium  stop targets only the selected task', 'shard 2/6'],
  },
  {
    id: 'gemini-build', harness: 'gemini', title: 'Build web client', status: 'running', canStop: false, ago: 38,
    cwd: '/workspace/outpost/web', command: 'npm run build',
    stopNote: 'Stopping individual tasks is not available for this connection.',
    output: [
      '> outpost-web build', '> tsc -b && vite build', '',
      'vite v8.4.0 building client environment for production...',
      'transforming...', '✓ 4547 modules transformed.', '',
      'rendering chunks...',
    ],
    nextOutput: ['computing gzip size...', 'dist/index.html                  1.05 kB │ gzip: 0.51 kB'],
  },
  {
    id: 'b9e61d0', harness: 'claude', title: 'Build container image', status: 'failed', canStop: false, ago: 322, ran: 46,
    cwd: '/workspace/outpost', command: 'docker build -t outpost:dev .', exitCode: 1,
    output: [
      '#1 [internal] load build definition from Dockerfile', '#1 DONE 0.0s', '',
      '#2 [internal] load metadata for node:22-alpine', '#2 DONE 1.2s', '',
      '#8 [web 4/6] RUN npm ci', '#8 added 312 packages in 18s', '#8 DONE 19.1s', '',
      '#9 [web 5/6] COPY . .',
      '#9 ERROR: failed to copy files: no space left on device', '',
      'ERROR: failed to solve: no space left on device',
    ],
  },
  {
    id: '37', harness: 'codex', title: 'Run host tests', status: 'completed', canStop: false, ago: 440, ran: 18.6,
    cwd: '/workspace/outpost', command: 'go test ./internal/host/...', exitCode: 0,
    output: [
      'ok   outpost/internal/host/harness/claudecode     0.412s',
      'ok   outpost/internal/host/harness/codex          0.381s',
      'ok   outpost/internal/host/session               2.104s',
      'ok   outpost/internal/host/peer                  0.893s',
      'ok   outpost/internal/host/wire                  0.016s',
      'ok   outpost/internal/host/process               1.201s',
    ],
  },
  {
    id: 'b31a6f2', harness: 'claude', title: 'Watch host logs', status: 'stopped', canStop: false, ago: 562, ran: 190,
    cwd: '/workspace/outpost', command: 'tail -f /tmp/outpost-host.log',
    output: [
      '14:25:01 host connected',
      '14:25:04 session subscribed',
      '14:26:12 background task started',
      '14:27:21 command completed: exit code 0',
    ],
  },
  {
    id: 'earlier-watch', harness: 'codex', title: 'Watch asset build', status: 'unknown', canStop: false, ago: 862,
    cwd: '/workspace/outpost/web', command: 'npm run build -- --watch', outputTruncated: true,
    output: ['14:23:02 build started...', '14:23:04 build complete. Watching for changes.'],
  },
]
