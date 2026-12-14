import { useEffect, useState } from 'react'

export function useMedia(query) {
  const get = () => (typeof window !== 'undefined' && window.matchMedia ? window.matchMedia(query).matches : false)
  const [match, setMatch] = useState(get)
  useEffect(() => {
    const m = window.matchMedia(query)
    const on = () => setMatch(m.matches)
    on()
    m.addEventListener('change', on)
    return () => m.removeEventListener('change', on)
  }, [query])
  return match
}
// The website is mobile only (client request, 99% of customers shop on a phone): wide screens get the same
// 560px mobile layout, centred. Set to false to bring the desktop layout (≥1024: top navigation, wider grids) back.
const MOBILE_ONLY = true
export const useDesktop = () => {
  const wide = useMedia('(min-width: 1024px)')
  return !MOBILE_ONLY && wide
}
