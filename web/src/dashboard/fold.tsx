import { createContext, useContext, useEffect, useId, useLayoutEffect, useRef, useState, type FocusEvent, type ReactNode } from "react"
import { ChevronDown, ChevronUp } from "lucide-react"
import { Button } from "@/components/ui/button"
import { foldLabel, foldState, type FoldNoun } from "@/lib/dashboard"

type FoldCount = { count?: number; noun: FoldNoun }
const FoldContext = createContext<((v: FoldCount | null) => void) | null>(null)

// useFoldCount tells the enclosing FoldCell how many items the card lists, so
// the fold button can say "Show all 12 hosts". Outside a FoldCell it does
// nothing.
export function useFoldCount(count: number | undefined, noun: FoldNoun): void {
  const set = useContext(FoldContext)
  useEffect(() => {
    if (!set) return
    set({ count, noun })
    return () => set(null)
    // noun is a constant per card type; its words key the effect.
  }, [set, count, noun.one, noun.many]) // eslint-disable-line react-hooks/exhaustive-deps
}

function blockSize(e: ResizeObserverEntry): number {
  return e.borderBoxSize?.[0]?.blockSize ?? (e.target as HTMLElement).offsetHeight
}

export function FoldCell({
  cap,
  expanded,
  onToggle,
  onExpand,
  onHeight,
  children,
}: {
  cap: number
  expanded: boolean
  onToggle: () => void
  onExpand: () => void
  onHeight: (px: number) => void
  children: ReactNode
}) {
  const bodyId = useId()
  const outer = useRef<HTMLDivElement>(null)
  const body = useRef<HTMLDivElement>(null)
  const inner = useRef<HTMLDivElement>(null)
  const [natural, setNatural] = useState(0)
  const [fold, setFold] = useState<FoldCount | null>(null)

  useLayoutEffect(() => {
    const el = inner.current
    if (!el) return
    // Measure before the first paint so a long card never shows unclipped.
    setNatural(el.offsetHeight)
    const ro = new ResizeObserver((es) => setNatural(blockSize(es[es.length - 1])))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  useEffect(() => {
    const el = outer.current
    if (!el) return
    const ro = new ResizeObserver((es) => onHeight(blockSize(es[es.length - 1])))
    ro.observe(el)
    return () => ro.disconnect()
  }, [onHeight])

  const { button, folded } = foldState(natural, cap, expanded)

  function onFocus(e: FocusEvent<HTMLDivElement>) {
    const b = body.current
    if (!b) return
    if (folded && (e.target as HTMLElement).getBoundingClientRect().bottom > b.getBoundingClientRect().bottom) onExpand()
  }

  return (
    <div ref={outer} className="dash-fold" data-folded={folded} style={folded ? { height: cap } : expanded ? undefined : { maxHeight: cap }}>
      <div ref={body} id={bodyId} className="dash-fold-body" onFocusCapture={onFocus}>
        <FoldContext.Provider value={setFold}>
          <div ref={inner}>{children}</div>
        </FoldContext.Provider>
      </div>
      {button && (
        <div className="dash-fold-bar">
          <Button variant="ghost" size="sm" className="h-full w-full justify-start" aria-expanded={expanded} aria-controls={bodyId} onClick={onToggle}>
            {expanded ? <ChevronUp aria-hidden /> : <ChevronDown aria-hidden />}
            {foldLabel(expanded, fold?.count, fold?.noun)}
          </Button>
        </div>
      )}
    </div>
  )
}
