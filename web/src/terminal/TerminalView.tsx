import { useEffect, useRef, useState } from 'react'
import '@xterm/xterm/css/xterm.css'
import { connect } from '../outpost/hosts'
import type { HostConnection } from '../outpost/connection'
import type { Shell } from './store'

// One shell on a machine. Its bytes travel as a stream inside the same encrypted channel as
// everything else, so the relay carries a terminal without being able to read it. When the
// connection drops the shell keeps running on the machine, and is picked up again from the
// byte this browser last saw.

const enc = new TextEncoder()

export function TerminalView({ hostId, shell, visible, onExit }: { hostId: string; shell: Shell; visible: boolean; onExit: () => void }) {
  const box = useRef<HTMLDivElement>(null)
  const [note, setNote] = useState('Opening…')
  const fitRef = useRef<() => void>(() => {})

  useEffect(() => {
    let live = true
    let dispose = () => {}
    ;(async () => {
      const [{ Terminal }, { FitAddon }, { WebLinksAddon }] = await Promise.all([import('@xterm/xterm'), import('@xterm/addon-fit'), import('@xterm/addon-web-links')])
      if (!live || !box.current) return
      const css = getComputedStyle(document.documentElement)
      const v = (n: string) => css.getPropertyValue(n).trim()
      const term = new Terminal({
        fontFamily: "'IBM Plex Mono', ui-monospace, Menlo, monospace",
        fontSize: 12.5,
        lineHeight: 1.25,
        cursorBlink: true,
        scrollback: 5000,
        theme: { background: '#0b0f13', foreground: '#d7ddd8', cursor: v('--accent') || '#76947d', selectionBackground: '#39453f' },
      })
      const fit = new FitAddon()
      term.loadAddon(fit)
      term.loadAddon(new WebLinksAddon())
      term.open(box.current)
      fit.fit()
      fitRef.current = () => fit.fit()

      let conn: HostConnection | undefined
      let channel: number | undefined
      let stop = () => {}
      let received = 0 // bytes of output seen, to resume from after a dropped connection
      let sent = 0 // where the next keystroke goes in the input stream
      let exited = false
      let opened = false

      const listen = (c: HostConnection, ch: number) => {
        stop()
        const offData = c.readStream(ch, {
          onData: (bytes) => {
            received += bytes.length
            term.write(bytes)
          },
          onEnd: () => {},
        })
        const offExit = c.on('process.exited', (p: { id: string }) => {
          if (p.id !== shell.id || exited) return
          exited = true
          onExit()
        })
        const offClose = c.onClose(() => {
          if (!live || exited) return
          setNote('Reconnecting…')
          void attach()
        })
        stop = () => (offData(), offExit(), offClose())
      }

      // Opens the shell the first time, and afterwards rejoins the one still running.
      const attach = async (attempt = 0): Promise<void> => {
        if (!live || exited) return
        try {
          const c = await connect(hostId)
          if (!live) return
          if (opened) {
            const res = await c.call<{ channels: { tty?: number; stdout?: number }; offsets?: { tty?: number; stdin?: number }; running: boolean }>('process.reattach', { id: shell.id, offsets: { tty: received } })
            if (!res.running) {
              exited = true
              return onExit()
            }
            channel = res.channels.tty ?? res.channels.stdout
            sent = res.offsets?.tty ?? res.offsets?.stdin ?? sent
          } else {
            const res = await c.call<{ channel: number }>('terminal.open', { id: shell.id, cols: term.cols, rows: term.rows, command: shell.command, cwd: shell.cwd, allowOutsideHome: true })
            channel = res.channel
            opened = true
          }
          conn = c
          if (channel !== undefined) listen(c, channel)
          setNote('')
          void c.call('process.resize', { id: shell.id, cols: term.cols, rows: term.rows }).catch(() => {})
        } catch (e) {
          if (!live) return
          const message = (e as Error).message ?? ''
          // The shell is gone from the machine (the agent restarted): nothing to rejoin.
          if (opened && /not found|no such|unknown/i.test(message)) {
            exited = true
            term.write('\r\n\x1b[2m[the shell ended]\x1b[0m\r\n')
            return setNote('')
          }
          setNote(attempt > 4 ? `Not connected: ${message}` : 'Reconnecting…')
          setTimeout(() => void attach(attempt + 1), Math.min(1000 * 2 ** attempt, 15000))
        }
      }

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
        onData.dispose()
        onResize.dispose()
        ro.disconnect()
        // Closing the tab ends the shell; a tmux session it was attached to lives on.
        if (!exited) void conn?.call('process.kill', { id: shell.id, signal: 'HUP' }).catch(() => {})
        term.dispose()
      }
    })()
    return () => {
      live = false
      dispose()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hostId, shell.id])

  // A terminal measured while hidden has no size; fit it when it comes back into view.
  useEffect(() => {
    if (visible) requestAnimationFrame(() => fitRef.current())
  }, [visible])

  return (
    <div className={visible ? 'relative min-h-0 flex-1' : 'hidden'} data-testid="terminal">
      <div ref={box} className="absolute inset-0 px-2 pt-1.5" />
      {note && <p className="pointer-events-none absolute left-3 top-2 font-mono text-[11px] text-slate-500">{note}</p>}
    </div>
  )
}
