import { Component, type ReactNode } from "react"
import type { Card } from "@/lib/dashboard"
import { cardType, type DashboardData } from "@/dashboard/registry"

// CardBody draws one card from the registry; a card type the browser does
// not know (a layout saved by a newer version) shows a plate that says so.
export function CardBody({ card, data, preview }: { card: Card; data: DashboardData; preview?: boolean }) {
  const t = cardType(card.type)
  const headingId = `card-${card.id}${preview ? "-preview" : ""}-h`
  if (!t) {
    return (
      <section aria-labelledby={headingId} className="h-full border border-dashed border-rule-strong bg-surface p-3 text-sm">
        <h2 id={headingId} className="font-bold">
          Unknown card
        </h2>
        <p className="mt-1 text-ink-2">
          This version of Panopticon has no card of type <span className="font-mono">{card.type}</span>. Remove it in edit mode, or update Panopticon.
        </p>
      </section>
    )
  }
  return (
    <CardBoundary type={t.label}>
      <t.View card={card} settings={t.read(card.settings)} data={data} headingId={headingId} preview={preview} />
    </CardBoundary>
  )
}

// CardBoundary keeps one broken card from taking the whole screen down.
class CardBoundary extends Component<{ type: string; children: ReactNode }, { error: string | null }> {
  state = { error: null as string | null }
  static getDerivedStateFromError(e: unknown) {
    return { error: e instanceof Error ? e.message : String(e) }
  }
  render() {
    if (this.state.error) {
      return (
        <div role="alert" className="h-full border border-blaze bg-blaze-wash p-3 text-sm">
          <p className="font-semibold text-blaze">The {this.props.type} card failed to draw</p>
          <p className="mt-1 text-ink-2">{this.state.error}. Reload the page; if it stays, edit or remove the card.</p>
        </div>
      )
    }
    return this.props.children
  }
}
