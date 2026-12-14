import type { CSSProperties } from 'react'
import { BAND_COLORS, gradeBand } from '../lib/bands'

// GradeBadge is the lag-under-load grade plate, filled with its band colour.
export default function GradeBadge({ grade }: { grade: string }) {
  const b = gradeBand(grade)
  return (
    <span
      className="grade-badge"
      data-band={b}
      style={{ '--band': BAND_COLORS[b] } as CSSProperties}
      aria-label={`Grade ${grade}`}
    >
      {grade}
    </span>
  )
}
