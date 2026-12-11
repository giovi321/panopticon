import { createContext, useContext, type ReactNode } from "react"
import type { useJSON } from "@/lib/data"
import type { Card, CardSettings, SizeLimits, Size } from "@/lib/dashboard"
import type { Host } from "@/lib/hosts"
import type { Issue } from "@/lib/issues"
import type { Tower } from "@/lib/stacklight"

// The card registry. A card type is one CardType value passed to
// registerCard (see cards/index.ts). Adding a type:
//
//  1. Write web/src/dashboard/cards/<type>.tsx exporting a CardType: its View
//     draws the card from the shared DashboardData (or its own useJSON with
//     data.tick), its Editor edits the type's own settings.
//  2. Register it in cards/index.ts.
//  3. Add the type with the same size limits to CardTypes in
//     internal/dashboard/dashboard.go; the server refuses unknown types.
//  4. Document it in docs/UI.md under "Status dashboard".

type Fetched<T> = ReturnType<typeof useJSON<T>>

// DashboardData is fetched once per tick by the Status screen and shared by
// every card, so ten cards do not make ten requests.
export type DashboardData = {
  tick: number
  hosts: Fetched<Host[]>
  issues: Fetched<Issue[]>
  rules: Fetched<{ enabled: boolean }[]>
  // light is GET /api/stacklight: null data with an error while the stack
  // light is switched off.
  light: Fetched<{ estate: Tower; nodes?: Record<string, Tower> }>
}

export type CardViewProps<S> = {
  card: Card
  settings: S
  data: DashboardData
  // headingId is unique on the page: the card's h2 takes it so the section
  // can be labelled by it.
  headingId: string
  // preview is true in the card settings dialog.
  preview?: boolean
}

export type CardEditorProps<S> = {
  idPrefix: string
  settings: S
  onChange: (next: S) => void
  data: DashboardData
  // size is the card's size in the Size tab, in columns and rows.
  size: Size
}

export interface CardType<S extends CardSettings = CardSettings> {
  // type is stored in the layout; never rename one that has shipped.
  type: string
  // label and description show in the card picker.
  label: string
  description: string
  // group is the picker heading the type is listed under.
  group: "Issues" | "Fleet" | "Figures" | string
  // sizing says what the card's height h means in view mode. "fill" (the
  // default): the card is exactly h rows high and its content is centred or
  // scaled in that area. "content": the card is as high as its content, up
  // to h rows, and folds the rest behind a "Show all" button.
  sizing?: "fill" | "content"
  // size: the default for a new card and the limits, the same as
  // CardTypes in internal/dashboard/dashboard.go.
  size: { initial: Size } & SizeLimits
  // read turns stored settings (any JSON object) into the type's settings,
  // filling defaults; it must accept {} and unknown keys.
  read: (raw: CardSettings) => S
  // write turns the type's settings into the stored form; without it the
  // settings are stored as they are.
  write?: (s: S) => CardSettings
  // title names the card in edit mode and on the phone list.
  title: (s: S, nameOf?: (id: string) => string) => string
  // summary is the short line under the title on the phone list.
  summary?: (s: S, data: DashboardData) => string
  // Thumb is the line drawing in the picker, about 72 by 48.
  Thumb: () => ReactNode
  View: (p: CardViewProps<S>) => ReactNode
  // Editor draws the type's own fields on the Card tab of card settings,
  // after the title field every card has.
  Editor?: (p: CardEditorProps<S>) => ReactNode
}

const registry = new Map<string, CardType>()

export function registerCard<S extends CardSettings>(t: CardType<S>) {
  registry.set(t.type, t as unknown as CardType)
}

export function cardType(type: string): CardType | undefined {
  return registry.get(type)
}

export function cardTypes(): CardType[] {
  return [...registry.values()]
}

// titleOf is the card's own title, or the type's.
export function titleOf(card: Card, nameOf?: (id: string) => string): string {
  const t = registry.get(card.type)
  return t ? t.title(t.read(card.settings), nameOf) : `Unknown card "${card.type}"`
}

// customTitle reads the optional title every card type stores.
export function customTitle(raw: CardSettings): string | undefined {
  return typeof raw.title === "string" && raw.title.trim() ? raw.title.trim().slice(0, 60) : undefined
}

export const DashboardDataContext = createContext<DashboardData | null>(null)

export function useDashboardData(): DashboardData {
  const d = useContext(DashboardDataContext)
  if (!d) throw new Error("useDashboardData outside the Status screen")
  return d
}

// normalizeCard puts a card's settings in the type's stored form, when the
// type has one (a gauge card never keeps a card-level node). The title stays
// as it is.
export function normalizeCard(card: Card): Card {
  const t = registry.get(card.type)
  if (!t?.write) return card
  const settings = t.write(t.read(card.settings))
  if (typeof card.settings.title === "string") settings.title = card.settings.title
  return { ...card, settings }
}
