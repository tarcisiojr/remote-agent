import { useState } from "react"

import { sortedFiles } from "@/lib/profiles"
import { cn } from "@/lib/utils"
import { Button } from "@/components/ui/button"

/**
 * Os arquivos de uma skill, como texto puro: quem recebe lê tudo o que o agente
 * vai ler, inclusive o que uma formatação esconderia.
 */
export function FileViewer({ files }: { files: Record<string, string> }) {
  const paths = sortedFiles(files)
  const [wanted, setWanted] = useState(paths[0])
  const selected = files[wanted] === undefined ? paths[0] : wanted
  return (
    <div className="flex w-full min-w-0 flex-col gap-2">
      {paths.length > 1 && <FilePicker paths={paths} selected={selected} onSelect={setWanted} />}
      <pre
        tabIndex={0}
        aria-label={`Conteúdo de ${selected}`}
        className="max-h-96 w-full overflow-auto rounded-md bg-muted/50 px-3 py-2 font-mono text-xs leading-5 break-words whitespace-pre-wrap outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
      >
        {files[selected]}
      </pre>
    </div>
  )
}

/** Escolha do arquivo aberto, pelo caminho. */
export function FilePicker({
  paths,
  selected,
  onSelect,
}: {
  paths: string[]
  selected: string
  onSelect: (path: string) => void
}) {
  return (
    <div role="group" aria-label="Arquivos da skill" className="flex max-h-40 flex-wrap gap-1 overflow-y-auto">
      {paths.map((p) => (
        <Button
          key={p}
          type="button"
          variant="ghost"
          size="sm"
          aria-pressed={p === selected}
          className={cn(
            "max-w-full px-2 font-mono text-xs font-normal pointer-coarse:h-11",
            p === selected && "bg-accent font-medium"
          )}
          onClick={() => onSelect(p)}
        >
          <span className="truncate">{p}</span>
        </Button>
      ))}
    </div>
  )
}
