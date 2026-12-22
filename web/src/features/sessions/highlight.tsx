import { excerpt, highlightParts, type Reason } from "./search"

/** Texto com os trechos procurados em destaque. */
export function Highlight({ text, words }: { text: string; words: string[] }) {
  if (words.length === 0) {
    return text
  }
  return highlightParts(text, words).map((part, i) =>
    part.match ? (
      <mark key={i} className="rounded-xs bg-foreground/15 font-semibold text-foreground">
        {part.text}
      </mark>
    ) : (
      part.text
    )
  )
}

/**
 * Por que o item apareceu: o campo e o trecho que casou, com até `lead`
 * caracteres antes dele. O texto inteiro fica no título.
 */
export function ReasonText({ reason, words, lead }: { reason: Reason; words: string[]; lead: number }) {
  return (
    <span className="block truncate text-xs text-muted-foreground" title={`${reason.label}: ${reason.text}`}>
      {reason.label}:{" "}
      <span className="font-mono">
        <Highlight text={excerpt(reason.text, words, lead)} words={words} />
      </span>
    </span>
  )
}
