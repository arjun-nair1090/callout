export default function GradeBadge({ grade }: { grade: string }) {
  const tone = grade.startsWith('A') ? 'good' : grade === 'B' ? 'ok' : 'bad'
  return (
    <span className={`grade-badge grade-${tone}`} aria-label={`Grade ${grade}`}>
      {grade}
    </span>
  )
}
