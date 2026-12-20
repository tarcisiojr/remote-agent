import { Button } from "@/components/ui/button"

interface PagedList {
  hasNextPage: boolean
  isFetchingNextPage: boolean
  isFetchNextPageError: boolean
  fetchNextPage: () => unknown
}

/** Pede a página seguinte; some quando a lista acabou. */
export function LoadMore({ list, label }: { list: PagedList; label: string }) {
  if (!list.hasNextPage) return null
  return (
    <div className="flex flex-wrap items-center gap-3">
      <Button
        variant="outline"
        size="sm"
        className="pointer-coarse:h-11"
        disabled={list.isFetchingNextPage}
        onClick={() => void list.fetchNextPage()}
      >
        {list.isFetchingNextPage ? "Carregando…" : label}
      </Button>
      {list.isFetchNextPageError && (
        <p role="alert" className="text-sm text-destructive">
          Não foi possível carregar o restante.
        </p>
      )}
    </div>
  )
}
