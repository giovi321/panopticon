import { linePath, sparkRange } from "@/lib/series"

// Sparkline: the trend of one value in a table cell, 60 by 18. A thin ink 3
// line on a scale around the data (at least 12 units tall, so a quiet host
// reads as a quiet line), with the newest value as a small square, ochre
// when it is at or over the limit. Decorative: the figure beside it carries
// the value, so it is hidden from screen readers.
export function Sparkline({ values, limit, width = 60, height = 18 }: { values: (number | null)[]; limit?: number; width?: number; height?: number }) {
  const known = values.filter((v): v is number => v !== null)
  if (known.length < 2) return <span aria-hidden className="inline-block" style={{ width, height }} />
  const [lo, hi] = sparkRange(known)
  const x = (i: number) => 1 + (i / (values.length - 1)) * (width - 4)
  const y = (v: number) => height - 1.5 - ((v - lo) / (hi - lo)) * (height - 3)
  let li = values.length - 1
  while (li >= 0 && values[li] === null) li--
  const last = values[li] as number
  const over = limit !== undefined && last >= limit
  return (
    <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} aria-hidden className="spark">
      <path d={linePath(values, x, y)} fill="none" className="spark-line" data-over={over} />
      <rect x={x(li) - 1.5} y={y(last) - 1.5} width={3} height={3} className="spark-end" data-over={over} />
    </svg>
  )
}
