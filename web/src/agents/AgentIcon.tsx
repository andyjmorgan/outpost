import { useId, useState } from 'react'
import { webUrl } from '../lib'

const graphemes = new Intl.Segmenter()

export function isAgentSvg(url?: URL | null) {
  return !!url && /\.svgz?$/i.test(url.pathname)
}

export function AgentIcon({ name, iconUrl, iconColor, px = 18 }: { name: string; iconUrl: string; iconColor?: string; px?: number }) {
  const filterId = useId()
  const color = iconColor && /^#[0-9a-f]{6}$/i.test(iconColor) ? iconColor : undefined
  const [failedUrl, setFailedUrl] = useState('')
  const size = { width: px, height: px }
  const url = webUrl(iconUrl)
  const allowed = url && (url.protocol === 'https:' || url.origin === location.origin)
  if (allowed && iconUrl !== failedUrl) {
    const svg = isAgentSvg(url)
    const filter = svg ? `url(#${color ? filterId : 'agent-icon-ink'})` : undefined
    return <>
      {svg && color && <svg aria-hidden="true" width="0" height="0" className="absolute">
        <defs><filter id={filterId} colorInterpolationFilters="sRGB">
          <feFlood floodColor={color} /><feComposite in2="SourceAlpha" operator="in" />
        </filter></defs>
      </svg>}
      <img src={iconUrl} alt="" referrerPolicy="no-referrer" style={{ ...size, filter }} className="shrink-0 object-contain" onError={() => setFailedUrl(iconUrl)} />
    </>
  }
  return (
    <span aria-hidden="true" style={{ ...size, fontSize: px, color }} className="grid shrink-0 place-items-center leading-none font-semibold text-muted-foreground">
      {graphemes.segment(name.trim()).containing(0)?.segment}
    </span>
  )
}
