import { useState } from 'react'
import { webUrl } from '../lib'

const graphemes = new Intl.Segmenter()

export function AgentIcon({ name, iconUrl, px = 18 }: { name: string; iconUrl: string; px?: number }) {
  const [failedUrl, setFailedUrl] = useState('')
  const size = { width: px, height: px }
  const url = webUrl(iconUrl)
  const allowed = url && (url.protocol === 'https:' || url.origin === location.origin)
  if (allowed && iconUrl !== failedUrl) {
    const filter = /\.svgz?$/i.test(url.pathname) ? 'url(#agent-icon-ink)' : undefined
    return <img src={iconUrl} alt="" referrerPolicy="no-referrer" style={{ ...size, filter }} className="shrink-0 object-contain" onError={() => setFailedUrl(iconUrl)} />
  }
  return (
    <span aria-hidden="true" style={{ ...size, fontSize: px }} className="grid shrink-0 place-items-center leading-none font-semibold text-accent">
      {graphemes.segment(name.trim()).containing(0)?.segment}
    </span>
  )
}
