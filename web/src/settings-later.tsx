// A section whose page comes with a later release.
export function LaterSection({ id, title, text }: { id: string; title: string; text: string }) {
  return (
    <section aria-labelledby={`${id}-h`} className="min-w-0 max-w-[60rem]">
      <h2 id={`${id}-h`} className="text-xl font-bold tracking-[-0.01em]">
        {title}
      </h2>
      <p className="mt-4 border border-rule-strong bg-surface p-4 text-sm text-ink-2">{text}</p>
    </section>
  )
}
