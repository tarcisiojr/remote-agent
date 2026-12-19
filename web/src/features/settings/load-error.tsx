import { Button } from "@/components/ui/button"

/** Falha ao carregar um bloco das configurações, com nova tentativa. */
export function LoadError({ what, error, onRetry }: { what: string; error: Error; onRetry: () => void }) {
  return (
    <div role="alert" className="flex max-w-2xl flex-wrap items-center gap-3 text-sm">
      <p className="text-destructive">
        Não foi possível carregar {what}: {error.message}
      </p>
      <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={onRetry}>
        Tentar de novo
      </Button>
    </div>
  )
}
