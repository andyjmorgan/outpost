import { useState } from 'react'
import { cn, webUrl } from '../lib'

const graphemes = new Intl.Segmenter()

export function AgentIcon({ name, iconUrl, px = 18, neutral = false }: { name: string; iconUrl: string; px?: number; neutral?: boolean }) {
  const [failedUrl, setFailedUrl] = useState('')
  const size = { width: px, height: px }
  const url = webUrl(iconUrl)
  const allowed = url && (url.protocol === 'https:' || url.origin === location.origin)
  if (allowed && iconUrl !== failedUrl) {
    const svg = /\.svgz?$/i.test(url.pathname)
    const filter = svg && !neutral ? 'url(#agent-icon-ink)' : undefined
    return <img src={iconUrl} alt="" referrerPolicy="no-referrer" style={{ ...size, filter }} className={cn('shrink-0 object-contain', svg && neutral && 'brightness-0 dark:invert')} onError={() => setFailedUrl(iconUrl)} />
  }
  return (
    <span aria-hidden="true" style={{ ...size, fontSize: px }} className={cn('grid shrink-0 place-items-center leading-none font-semibold', neutral ? 'text-foreground' : 'text-accent')}>
      {graphemes.segment(name.trim()).containing(0)?.segment}
    </span>
  )
}
