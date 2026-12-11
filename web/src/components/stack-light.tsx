import type { CSSProperties } from "react"
import { cn } from "@/lib/utils"
import { emptyTower, towerLabel, type Tower } from "@/lib/stacklight"

export type TowerSize = "lg" | "ml" | "md" | "sm"

/**
 * Stack light: a signal tower drawn flat. A dark housing with a cap and a
 * post, lamps as square plates top to bottom (red, yellow, green, blue,
 * white). A lit lamp is solid, an unlit lamp a faint tint of its colour, a
 * blinking lamp flashes at the tower's rate until the issue is seen.
 * Sizes: lg 30px (settings preview, dashboard card), ml 16px (issue page),
 * md 12px (lists and host rows), sm 8px (dense rows on a phone). Styles live
 * in index.css (.tower, .lamp); under reduced motion a blinking lamp stops
 * and gets a ring of its own colour instead.
 */
export function StackLight({
  tower,
  size = "md",
  lamps = 5,
  className,
  label,
}: {
  tower: Tower | null | undefined
  size?: TowerSize
  lamps?: number
  className?: string
  label?: string
}) {
  const t = tower ?? emptyTower(lamps)
  const text = label ?? towerLabel(tower)
  return (
    <span
      role="img"
      aria-label={text}
      title={text}
      className={cn("tower", className)}
      data-size={size}
      style={{ "--lamp-period": `${1 / (t.rateHz || 1)}s` } as CSSProperties}
    >
      {size !== "sm" && <span className="tower-cap" />}
      <span className="tower-lamps">
        {t.lamps.map((l) => (
          <span key={l.color} className="lamp" data-c={l.color} data-s={l.state} />
        ))}
      </span>
      {size !== "sm" && <span className="tower-post" />}
      {size === "lg" && <span className="tower-base" />}
    </span>
  )
}
