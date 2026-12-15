import type { HostConnection } from '../outpost/connection'
import { MAX_TRANSFER, receiveBytes, saveBytes, sha256Hex } from '../outpost/fileTransfer'
import { refusal } from '../outpost/sessions'

async function backup(conn: HostConnection, id: string, revision: string) {
  const stream = await conn.call('agents.backup', { id, revision }, 60_000)
  const bytes = await receiveBytes(conn, stream)
  return { bytes, snapshot: stream.snapshot }
}

export async function downloadAgent(conn: HostConnection, id: string, name: string, revision: string) {
  const { bytes } = await backup(conn, id, revision)
  const stem = name.replace(/[^\p{L}\p{N} _-]/gu, '_').slice(0, 80)
  return saveBytes(bytes, `outpost-${stem}.zip`)
}

export async function restoreAgent(conn: HostConnection, bytes: Uint8Array, cwd: string, id?: string) {
  if (!bytes.length || bytes.length > MAX_TRANSFER) throw new Error('Choose a ZIP file up to 64 MiB.')
  const sha256 = await sha256Hex(bytes)
  const { channel, revision } = await conn.call('agents.restore', { id, cwd, size: bytes.length, sha256 })
  // The host closes its half only after verifying and committing the entire archive.
  let stop = () => {}
  let offClose = () => {}
  await new Promise<void>((resolve, reject) => {
    offClose = conn.onClose(() => reject(new Error('Connection lost. Check Agents before trying again.')))
    stop = conn.readStream(channel, {
      onData: () => {},
      onError: (message) => reject(new Error(message)),
      onEnd: resolve,
    })
    conn.writeStream(channel, 0, bytes)
    conn.endStream(channel, bytes.length)
  }).finally(() => { stop(); offClose() })
  return revision
}

export async function moveAgent(from: HostConnection, to: HostConnection, id: string, cwd: string, sourceRevision: string) {
  const { bytes, snapshot } = await backup(from, id, sourceRevision)
  const revision = await restoreAgent(to, bytes, cwd, id)
  try {
    const saved = await to.call('agents.readDefinition', { id })
    if (!revision || saved.revision !== revision || saved.id !== id) throw new Error('Could not verify the destination agent.')
    await from.call('agents.finishMove', { id, snapshot }, 60_000)
  } catch (error) {
    throw new Error(`The copy was saved. Check both machines before starting its timers. ${refusal(error)}`)
  }
  try {
    await to.call('agents.applyTimers', { id, revision }, 60_000)
  } catch (error) {
    throw new Error(`The agent moved. Check its timers on the destination. ${refusal(error)}`)
  }
}
