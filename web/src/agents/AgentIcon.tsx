import { useState } from 'react'

const graphemes = new Intl.Segmenter()

export function AgentIcon({ name, iconUrl, small }: { name: string; iconUrl: string; small?: boolean }) {
  const [failedUrl, setFailedUrl] = useState('')
  const size = small ? 'size-6 rounded-md text-xs' : 'size-8 rounded-lg text-sm'
  const localIcon = URL.canParse(iconUrl) && new URL(iconUrl).origin === window.location.origin
  if (localIcon && iconUrl !== failedUrl) {
    return <img src={iconUrl} alt="" referrerPolicy="no-referrer" className={size + ' shrink-0 object-cover'} onError={() => setFailedUrl(iconUrl)} />
  }
  return (
    <span aria-hidden="true" className={size + ' grid shrink-0 place-items-center bg-accent leading-none font-semibold text-on-accent'}>
      {graphemes.segment(name.trim()).containing(0)?.segment}
    </span>
  )
}
