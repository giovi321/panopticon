import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "@/lib/utils"

const badgeVariants = cva(
  "inline-flex items-center gap-1 rounded-sm px-1.5 py-0.5 font-mono text-[0.75rem] leading-none tabular",
  {
    variants: {
      variant: {
        default: "border border-rule-strong text-ink-2",
        critical: "bg-blaze text-surface",
        warning: "border border-ochre text-ochre",
        agent: "border border-alpine text-alpine",
      },
    },
    defaultVariants: { variant: "default" },
  },
)

export function Badge({
  className,
  variant,
  ...props
}: React.HTMLAttributes<HTMLSpanElement> & VariantProps<typeof badgeVariants>) {
  return <span className={cn(badgeVariants({ variant }), className)} {...props} />
}
