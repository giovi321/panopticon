// Label and segmented control the card editors share.

// Label for a field, the same as the card dialog's.
export function FieldLabel({ htmlFor, children }: { htmlFor: string; children: React.ReactNode }) {
  return (
    <label htmlFor={htmlFor} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
      {children}
    </label>
  )
}

// Segmented: squared buttons sharing a border, the chosen one ink, as the
// issues filter (aria-pressed).
export function Segmented<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: T
  options: { id: T; label: string }[]
  onChange: (v: T) => void
}) {
  return (
    <div role="group" aria-label={label} className="flex">
      {options.map((o) => (
        <button
          key={o.id}
          type="button"
          aria-pressed={value === o.id}
          onClick={() => onChange(o.id)}
          className="seg font-mono"
        >
          {o.label}
        </button>
      ))}
    </div>
  )
}
