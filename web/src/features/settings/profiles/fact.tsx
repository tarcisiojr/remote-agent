/** Um dado com rótulo, numa lista de definições. */
export function Fact({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="contents">
      <dt className="text-muted-foreground max-sm:mt-1">{label}</dt>
      <dd className="min-w-0">{children}</dd>
    </div>
  )
}
