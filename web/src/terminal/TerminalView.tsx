import { useEffect, useRef, useState } from 'react'
import '@xterm/xterm/css/xterm.css'
import { connect, whenBack } from '../outpost/hosts'
import { RpcError, type HostConnection } from '../outpost/connection'
import type { Shell } from './store'
import { usePalette, useTheme } from '../theme'

// One shell on a machine. Its bytes travel as a stream inside the same encrypted channel as
// everything else, so the relay carries a terminal without being able to read it. When the
// connection drops the shell keeps running on the machine, and is picked up again from the
// byte this browser last saw.

const enc = new TextEncoder()
// The same rule as the connection itself (outpost/hosts.ts): five tries, then stop and say so.
const WAITS = [1000, 2000, 5000, 10000]
const ATTEMPTS = WAITS.length + 1

// xterm.js's default ANSI colours, and darker stand-ins on a light page, where yellow, cyan and
// white would wash out. The same as iOS (TerminalPalette.swift).
const ANSI_DARK = ['#2e3436', '#cc0000', '#4e9a06', '#c4a000', '#3465a4', '#75507b', '#06989a', '#d3d7cf', '#555753', '#ef2929', '#8ae234', '#fce94f', '#729fcf', '#ad7fa8', '#34e2e2', '#eeeeec']
const ANSI_LIGHT = ['#2e3436', '#b42318', '#1e7a36', '#8a6100', '#1f5fad', '#7a3e8c', '#0b6e73', '#6b7280', '#555753', '#d92d20', '#2e8b47', '#9e7500', '#2970cc', '#8e4fa3', '#0e8a90', '#4b5563']
const ANSI_NAMES = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white'] as const

/** The terminal's colours, read from the page's --term tokens: light or dark with the app, in its palette. */
function terminalTheme() {
  const css = getComputedStyle(document.documentElement)
  const v = (n: string) => css.getPropertyValue(n).trim()
  const ansi = document.documentElement.classList.contains('dark') ? ANSI_DARK : ANSI_LIGHT
  const named = Object.fromEntries(ANSI_NAMES.flatMap((n, i) => [[n, ansi[i]], ['bright' + n[0].toUpperCase() + n.slice(1), ansi[i + 8]]]))
  const background = v('--term')
  return { ...named, background, foreground: v('--term-foreground'), cursor: v('--term-caret'), cursorAccent: background, selectionBackground: v('--term-selection') }
}

/** onGone, when given, hears that the machine no longer has the shell at all (its agent restarted). */
export function TerminalView({ hostId, shell, visible, onExit, onGone }: { hostId: string; shell: Shell; visible: boolean; onExit: () => void; onGone?: () => void }) {
  const box = useRef<HTMLDivElement>(null)
  const [note, setNote] = useState('Opening…')
  const [retry, setRetry] = useState<(() => void) | null>(null)
  const fitRef = useRef<() => void>(() => {})
  const repaintRef = useRef<() => void>(() => {})
  const mode = useTheme()
  const palette = usePalette()

  useEffect(() => {
    let live = true
    let dispose = () => {}
    ;(async () => {
      const [{ Terminal }, { FitAddon }, { WebLinksAddon }] = await Promise.all([import('@xterm/xterm'), import('@xterm/addon-fit'), import('@xterm/addon-web-links')])
      if (!live || !box.current) return
      const term = new Terminal({
        fontFamily: "'IBM Plex Mono', ui-monospace, Menlo, monospace",
        fontSize: 12.5,
        lineHeight: 1.25,
        cursorBlink: true,
        scrollback: 5000,
        theme: terminalTheme(),
      })
      const fit = new FitAddon()
      term.loadAddon(fit)
      term.loadAddon(new WebLinksAddon())
      term.open(box.current)
      fit.fit()
      fitRef.current = () => fit.fit()
      repaintRef.current = () => {
        term.options.theme = terminalTheme()
      }

      let conn: HostConnection | undefined
      let channel: number | undefined
      let stop = () => {}
      let received = 0 // bytes of output seen, to resume from after a dropped connection
      let sent = 0 // where the next keystroke goes in the input stream
      let exited = false
      let opened = false
      let tries = 0
      let timer: ReturnType<typeof setTimeout> | undefined
      // Until the shell is joined again, keystrokes have nowhere to go: say so, not "ready".
      const lost = (why: string, retry: boolean) => {
        conn = undefined
        channel = undefined
        setNote(why)
        setRetry(retry ? () => () => again() : null)
      }

      const listen = (c: HostConnection, ch: number) => {
        stop()
        const offData = c.readStream(ch, {
          onData: (bytes) => {
            received += bytes.length
            term.write(bytes)
          },
          onEnd: () => {},
          onError: (message) => {
            if (!live || exited || c.closedReason !== null) return
            stop()
            // Another window took this shell over: taking it back by itself would only fight it.
            if (/reattached/i.test(message)) return lost('Open in another window', true)
            lost('Reconnecting…', false)
            void attach()
          },
        })
        const offExit = c.on('process.exited', (p) => {
          if (p.id !== shell.id || exited) return
          exited = true
          onExit()
        })
        const offClose = c.onClose(() => {
          if (!live || exited) return
          lost('Reconnecting…', false)
          void attach()
        })
        stop = () => (offData(), offExit(), offClose())
      }

      // Rejoins the shell still running on the machine.
      const reattach = async (c: HostConnection) => {
        const res = await c.call('process.reattach', { id: shell.id, offsets: { tty: received } })
        if (!res.running) {
          exited = true
          onExit()
          return false
        }
        channel = res.channels.tty ?? res.channels.stdout
        // The input position, not the output one: keys sent from anywhere else count too.
        sent = res.offsets?.stdin ?? sent
        return true
      }

      // Opens the shell the first time, and afterwards rejoins the one still running. Five
      // tries with a longer wait before each, then it stops and offers to try again.
      const attach = async (): Promise<void> => {
        if (!live || exited) return
        clearTimeout(timer)
        try {
          const c = await connect(hostId)
          if (!live) return
          if (opened) {
            if (!(await reattach(c))) return
          } else {
            try {
              const res = await c.call('terminal.open', { id: shell.id, cols: term.cols, rows: term.rows, command: shell.command, cwd: shell.cwd, allowOutsideHome: true })
              opened = true
              // The tab closed while the machine was starting the shell: nothing is left to end it.
              if (!live) return void c.call('process.kill', { id: shell.id, signal: 'HUP' }).catch(() => {})
              channel = res.channel
            } catch (e) {
              // The first open reached the machine but its answer was lost with the connection:
              // the id is this view's own, so the shell it names is the one to rejoin.
              if (!(e instanceof RpcError && /already in use/i.test(e.message))) throw e
              opened = true
              if (!live) return void c.call('process.kill', { id: shell.id, signal: 'HUP' }).catch(() => {})
              if (!(await reattach(c))) return
            }
          }
          if (!live) return
          conn = c
          tries = 0
          if (channel !== undefined) listen(c, channel)
          setNote('')
          setRetry(null)
          void c.call('process.resize', { id: shell.id, cols: term.cols, rows: term.rows }).catch(() => {})
        } catch (e) {
          if (!live) return
          const message = (e as Error).message ?? ''
          // The shell is gone from the machine (the agent restarted): nothing to rejoin.
          if (opened && /not found|no such|unknown/i.test(message)) {
            exited = true
            term.write('\r\n\x1b[2m[the shell ended]\x1b[0m\r\n')
            setRetry(null)
            onGone?.()
            return setNote('')
          }
          tries++
          if (tries >= ATTEMPTS) return lost('Not connected', true)
          lost('Reconnecting…', false)
          timer = setTimeout(() => void attach(), WAITS[tries - 1])
        }
      }
      const again = () => {
        tries = 0
        lost('Reconnecting…', false)
        void attach()
      }
      // The machine is reachable again (another page reconnected it): rejoin without a tap.
      const offBack = whenBack(hostId, () => {
        if (live && !exited && !conn && tries >= ATTEMPTS) again()
      })

      const onData = term.onData((data) => {
        if (!conn || channel === undefined || conn.closedReason !== null) return
        try {
          sent = conn.writeStream(channel, sent, enc.encode(data))
        } catch {
          // The connection is going; the keystroke is lost and the shell is rejoined shortly.
        }
      })
      const onResize = term.onResize(({ cols, rows }) => void conn?.call('process.resize', { id: shell.id, cols, rows }).catch(() => {}))
      const ro = new ResizeObserver(() => box.current?.offsetParent && fit.fit())
      ro.observe(box.current)
      void attach()

      dispose = () => {
        stop()
        offBack()
        clearTimeout(timer)
        onData.dispose()
        onResize.dispose()
        ro.disconnect()
        // Closing the tab ends the shell; a tmux session it was attached to lives on. Mid-way
        // through reconnecting there is no connection in hand, so one is asked for. A shell
        // still being opened is ended when the machine's answer arrives, in attach.
        if (!exited && opened)
          void (conn ? Promise.resolve(conn) : connect(hostId))
            .then((c) => c.call('process.kill', { id: shell.id, signal: 'HUP' }))
            .catch(() => {})
        term.dispose()
      }
    })()
    return () => {
      live = false
      dispose()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hostId, shell.id])

  // Follow the app between light and dark, and between palettes, without reopening the shell.
  useEffect(() => {
    repaintRef.current()
  }, [mode, palette])

  // A terminal measured while hidden has no size; fit it when it comes back into view.
  useEffect(() => {
    if (visible) requestAnimationFrame(() => fitRef.current())
  }, [visible])

  return (
    <div className={visible ? 'relative min-h-0 flex-1' : 'hidden'} data-testid="terminal">
      <div ref={box} className="absolute inset-0 px-2 pt-1.5" />
      {note && (
        <p className="absolute left-3 top-2 flex items-center gap-2 font-mono text-[11px] text-term-note">
          {note}
          {retry && (
            <button type="button" onClick={retry} className="cursor-pointer rounded-md border border-term-hairline px-1.5 text-term-chrome-foreground hover:bg-term-chrome">
              Retry
            </button>
          )}
        </p>
      )}
    </div>
  )
}
