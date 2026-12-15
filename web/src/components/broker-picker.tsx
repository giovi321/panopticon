import { OptionPicker } from "@/components/option-picker"
import { useJSON } from "@/lib/data"
import { brokerOptions, defaultLabel, isMissing, type BrokersAnswer } from "@/lib/brokers"

// BrokerPicker picks the MQTT broker a consumer publishes on. The first option
// is the default broker; an id that no broker has any more is shown as
// missing, never as the default.

type Props = {
  id: string
  label?: string
  value: string
  onChange: (v: string) => void
  invalid?: boolean
  describedBy?: string
  className?: string
}

export function BrokerPicker(p: Props) {
  const list = useJSON<BrokersAnswer>("/api/brokers", 0)
  return <BrokerPickerView {...p} answer={list.data} loading={!list.data && !list.error} error={list.error} />
}

// BrokerPickerView is the picker with its list passed in.
export function BrokerPickerView({ id, label = "MQTT broker", value, onChange, invalid, describedBy, className, answer, loading, error }: Props & { answer: BrokersAnswer | null; loading?: boolean; error?: string | null }) {
  const missing = isMissing(value, answer)
  const hint = missing ? `${id}-missing` : undefined
  return (
    <div className="grid gap-1">
      <OptionPicker
        id={id}
        label={label}
        options={brokerOptions(answer, value)}
        value={[value]}
        onChange={(v) => onChange(v[0] ?? "")}
        emptyLabel={defaultLabel(answer)}
        loading={loading}
        error={error}
        invalid={invalid || missing}
        describedBy={[describedBy, hint].filter(Boolean).join(" ") || undefined}
        className={className ?? "max-w-[24rem]"}
      />
      {missing && (
        <p id={hint} className="text-[0.8125rem] font-semibold text-blaze">
          No MQTT broker has the id {value}. Pick another broker or the default.
        </p>
      )}
    </div>
  )
}
