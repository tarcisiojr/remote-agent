import { useMemo } from "react"
import { encode } from "uqr"

/** Lado de cada quadradinho, em pixels: menor que isto, a câmera custa a separá-los. */
const MODULE = 4

/** QR code desenhado aqui mesmo: o conteúdo é um segredo e não vai a nenhum serviço. */
export function QRCode({ value, label }: { value: string; label: string }) {
  const { size, path } = useMemo(() => {
    const { data, size } = encode(value, { ecc: "M", border: 4 })
    const path = data.flatMap((row, y) => row.map((dark, x) => (dark ? `M${x} ${y}h1v1h-1z` : ""))).join("")
    return { size, path }
  }, [value])
  return (
    <svg
      role="img"
      aria-label={label}
      viewBox={`0 0 ${size} ${size}`}
      shapeRendering="crispEdges"
      // Escuro sobre claro nos dois temas: muitos leitores não entendem o contrário.
      style={{ width: Math.max(192, size * MODULE) }}
      className="aspect-square h-auto max-w-full shrink-0 rounded-lg border border-border bg-background fill-foreground dark:bg-foreground dark:fill-background"
    >
      <path d={path} />
    </svg>
  )
}
