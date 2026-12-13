// LoadFailure is the error state of a settings section: the heading and the
// intro stay, the message says what failed, and the page retries on its own.
export function LoadFailure({ id, title, intro, what, message }: { id: string; title: string; intro: string; what: string; message: string }) {
  return (
    <section aria-labelledby={id} className="min-w-0 max-w-[60rem]">
      <div className="mb-4">
        <h2 id={id} className="text-xl font-bold tracking-[-0.01em]">
          {title}
        </h2>
        <p className="mt-0.5 text-sm text-ink-2">{intro}</p>
      </div>
      <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
        <p className="font-semibold text-blaze">Could not load {what}</p>
        <p className="mt-1 text-ink-2">{message}. This page retries every 30 s.</p>
      </div>
    </section>
  )
}
