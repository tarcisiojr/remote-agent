import { Button } from "@/components/ui/button"

/** Alguém salvou enquanto a pessoa editava: ela vê a outra versão antes de decidir. */
export function NewerVersion({ onLoad }: { onLoad: () => void }) {
  return (
    <p role="alert" className="flex flex-wrap items-center gap-2 text-sm">
      Alguém salvou outra versão. Copie o que quiser manter antes de abri-la.
      <Button type="button" variant="outline" size="sm" className="pointer-coarse:h-11" onClick={onLoad}>
        Descartar a minha e ver a nova
      </Button>
    </p>
  )
}
