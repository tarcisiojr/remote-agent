import { parseMarkdown, type Block, type Inline } from "@/lib/markdown"
import { cn } from "@/lib/utils"

const DEPTH = ["", "ml-4", "ml-8", "ml-12"]

/** Markdown escrito por pessoas, sem HTML e sem imagens. */
export function Markdown({ text, className }: { text: string; className?: string }) {
  return (
    <div className={cn("flex max-w-[75ch] flex-col gap-2.5 text-sm break-words", className)}>
      {parseMarkdown(text).map((b, i) => (
        <BlockView key={i} block={b} />
      ))}
    </div>
  )
}

function BlockView({ block }: { block: Block }) {
  switch (block.kind) {
    case "heading":
      // Os níveis da página já estão em uso: aqui o título é só do texto.
      return (
        <p className={cn("pt-1.5 font-semibold first:pt-0", block.level === 1 && "text-base")}>
          <Inlines nodes={block.content} />
        </p>
      )
    case "list": {
      const List = block.ordered ? "ol" : "ul"
      return (
        <List className={cn("flex flex-col gap-1 pl-5", block.ordered ? "list-decimal" : "list-disc")}>
          {block.items.map((item, i) => (
            <li key={i} className={DEPTH[item.depth]}>
              <Inlines nodes={item.content} />
            </li>
          ))}
        </List>
      )
    }
    case "code":
      return (
        <pre className="overflow-x-auto rounded-md bg-muted px-3 py-2 font-mono text-xs leading-5">
          {block.info && <span className="block text-muted-foreground">{block.info}</span>}
          <code>{block.text}</code>
        </pre>
      )
    case "rule":
      return <hr className="border-border" />
    default:
      return (
        <p className={cn(block.kind === "quote" && "text-muted-foreground italic")}>
          <Inlines nodes={block.content} />
        </p>
      )
  }
}

function Inlines({ nodes }: { nodes: Inline[] }) {
  return nodes.map((n, i) => {
    switch (n.kind) {
      case "code":
        return (
          <code key={i} className="rounded bg-muted px-1 py-0.5 font-mono text-[0.85em]">
            {n.text}
          </code>
        )
      case "strong":
        return <strong key={i}>{n.text}</strong>
      case "em":
        return <em key={i}>{n.text}</em>
      case "link":
        return (
          <a key={i} href={n.href} target="_blank" rel="noreferrer" className="underline underline-offset-2">
            {n.text}
          </a>
        )
      default:
        return n.text
    }
  })
}
