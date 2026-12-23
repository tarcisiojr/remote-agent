import { useContext, useEffect, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { ServerOffIcon } from "lucide-react"

import { BrandMark } from "@/components/brand"
import { Button } from "@/components/ui/button"
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { Skeleton } from "@/components/ui/skeleton"
import { api, isUnauthenticated, type Me } from "@/lib/api"
import { LoginScreen } from "./login-screen"
import { LoginWatch, useLoginEnd } from "./login-watch"
import { MeContext } from "./me-context"
import { useProductName } from "./use-product-name"
import { queryKeys } from "@/lib/query-keys"

/** Usuário autenticado; só pode ser usado dentro do AuthGate. */
export function useMe(): Me {
  const me = useContext(MeContext)
  if (!me) {
    throw new Error("useMe precisa estar dentro de AuthGate")
  }
  return me
}

/** Mostra o login enquanto não houver sessão; depois, a aplicação. */
export function AuthGate({ children }: { children: ReactNode }) {
  const productName = useProductName()
  const me = useQuery({ queryKey: queryKeys.me, queryFn: () => api.me(), retry: false, staleTime: 60_000 })
  // Depois do login, o título é da aplicação: ele conta as sessões que esperam.
  const loggedIn = me.isSuccess
  const [again, setAgain] = useState(false)
  useLoginEnd()
  useEffect(() => {
    if (!loggedIn) {
      document.title = productName
    }
  }, [productName, loggedIn])

  if (me.isPending) {
    return (
      <div className="flex h-svh flex-col items-center justify-center gap-4" aria-busy="true" aria-label="Carregando">
        <BrandMark className="size-8" />
        <Skeleton className="h-4 w-48" />
      </div>
    )
  }
  if (me.isError) {
    return isUnauthenticated(me.error) ? (
      <LoginScreen ended={!!me.data} onEntered={() => setAgain(false)} />
    ) : (
      <Unavailable productName={productName} onRetry={() => void me.refetch()} />
    )
  }
  if (again) {
    return <LoginScreen onEntered={() => setAgain(false)} onCancel={() => setAgain(false)} />
  }
  return (
    <MeContext.Provider value={me.data}>
      <LoginWatch onEnterAgain={() => setAgain(true)} />
      {children}
    </MeContext.Provider>
  )
}

function Unavailable({ productName, onRetry }: { productName: string; onRetry: () => void }) {
  return (
    <Empty className="relative h-svh">
      <BrandMark label={productName} className="absolute top-6 left-1/2 size-8 -translate-x-1/2" />
      <EmptyHeader>
        <EmptyMedia variant="icon">
          <ServerOffIcon />
        </EmptyMedia>
        <EmptyTitle>Plataforma indisponível</EmptyTitle>
        <EmptyDescription>
          O servidor não respondeu. Suas sandboxes continuam rodando; tente de novo em instantes.
          {import.meta.env.DEV && (
            <>
              {" "}
              No ambiente local, confira se ele está de pé (<code className="font-mono">make up</code>).
            </>
          )}
        </EmptyDescription>
      </EmptyHeader>
      <EmptyContent>
        <Button variant="outline" onClick={onRetry}>
          Tentar de novo
        </Button>
      </EmptyContent>
    </Empty>
  )
}
