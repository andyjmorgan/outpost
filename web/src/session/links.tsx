import { find } from 'linkifyjs'
import type { ReactNode } from 'react'
import { webUrl } from '../lib'

/** Link web addresses in prompts and output while keeping their original text and spacing. */
export function LinkedText({ children }: { children: string }) {
  if (!/(?:https?:\/\/|www\.)/i.test(children)) return children

  const parts: ReactNode[] = []
  let end = 0
  // Backticks often quote a URL in a prompt. Treat them as delimiters without moving any offsets.
  const matches = find(children.replaceAll('`', ' '), 'url', { defaultProtocol: 'https' })
  for (const match of matches) {
    if (!/^(?:https?:\/\/|www\.)/i.test(match.value) || !webUrl(match.href)) continue
    parts.push(children.slice(end, match.start))
    parts.push(<a key={match.start} className="session-link" href={match.href} target="_blank" rel="noreferrer">{match.value}</a>)
    end = match.end
  }
  return end ? [...parts, children.slice(end)] : children
}
