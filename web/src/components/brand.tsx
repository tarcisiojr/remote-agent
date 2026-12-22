import { cn } from "cn"

import { DEFAULT_PRODUCT_NAME } from "@/lib/product"

interface BrandMarkProps {
  /** Nome acessível, para quando a marca está sozinha. Sem ele, ela é decorativa. */
  label?: string
  className?: string
}

/**
 * A marca: um R feito da haste, do `>` e do `_` do terminal. A tinta é a do texto
 * em volta e o `>` é o acento do tema, inclusive o de um tema da organização.
 * O mesmo desenho está em `public/favicon.svg` e em `docs/assets`.
 */
export function BrandMark({ label, className }: BrandMarkProps) {
  return (
    <svg
      viewBox="0 0 64 64"
      fill="none"
      strokeWidth="8"
      strokeLinecap="round"
      strokeLinejoin="round"
      className={cn("size-5 shrink-0", className)}
      {...(label ? { role: "img", "aria-label": label } : { "aria-hidden": true })}
    >
      <path d="M14 54V10M32 54h18" className="stroke-current" />
      <path d="M28 12l20 12-20 12" className="stroke-primary" />
    </svg>
  )
}

/**
 * A marca com o nome ao lado. O nome padrão aparece em minúsculas só na tela: o
 * texto continua "Remote Agents" para o leitor de tela. O nome que a organização
 * escolheu fica como ela escreveu.
 */
export function Brand({ name, markClassName }: { name: string; markClassName?: string }) {
  return (
    <span className="flex min-w-0 items-center gap-2 font-mono font-medium">
      <BrandMark className={markClassName} />
      <span className={cn("truncate", name === DEFAULT_PRODUCT_NAME && "lowercase")}>{name}</span>
    </span>
  )
}
