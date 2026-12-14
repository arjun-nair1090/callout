import { bandVar, gradeBand } from '../lib/bands'

// GradeBadge is the lag-under-load grade plate, filled with its band colour.
export default function GradeBadge({ grade }: { grade: string }) {
  const b = gradeBand(grade)
  return (
    <span className="plate grade-badge" role="img" data-band={b} style={bandVar(b)} aria-label={`Grade ${grade}`}>
      {grade}
    </span>
  )
}
