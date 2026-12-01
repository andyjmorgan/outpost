import { useState } from 'react'

const graphemes = new Intl.Segmenter()

export function AgentIcon({ name, iconUrl, px = 18 }: { name: string; iconUrl: string; px?: number }) {
  const [failedUrl, setFailedUrl] = useState('')
  const style = { width: px, height: px, fontSize: Math.round(px * 0.68) }
  const url = URL.canParse(iconUrl) ? new URL(iconUrl) : null
  const allowed = url && (url.protocol === 'https:' || (url.protocol === 'http:' && url.origin === location.origin))
  if (allowed && iconUrl !== failedUrl) {
    return <img src={iconUrl} alt="" referrerPolicy="no-referrer" style={style} className="shrink-0 rounded-[3px] bg-accent object-contain" onError={() => setFailedUrl(iconUrl)} />
  }
  return (
    <span aria-hidden="true" style={style} className="grid shrink-0 place-items-center rounded-[3px] bg-accent leading-none font-semibold text-on-accent">
      {graphemes.segment(name.trim()).containing(0)?.segment}
    </span>
  )
}
