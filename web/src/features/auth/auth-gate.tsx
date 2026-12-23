import { useContext, useEffect, useState, type ReactNode } from "react"
import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query"
import { ServerOffIcon } from "lucide-react"

import { BrandMark } from "@/components/brand"
import { Button } from "@/components/ui/button"
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { Skeleton } from "@/components/ui/skeleton"
import { api, isUnauthenticated, type Me } from "@/lib/api"
import { EnterAgain } from "./enter-again"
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

/** Lê quem está conectado. Se não é mais a mesma pessoa, nada do que se leu antes fica. */
async function readMe(queryClient: QueryClient): Promise<Me> {
  const me = await api.me()
  const before = queryClient.getQueryData<Me>(queryKeys.me)
  if (before && before.id !== me.id) {
    queryClient.removeQueries({ predicate: (q) => q.queryKey[0] !== queryKeys.me[0] })
  }
  return me
}

/** Mostra o login enquanto não houver sessão; depois, a aplicação. */
export function AuthGate({ children }: { children: ReactNode }) {
  const productName = useProductName()
  const queryClient = useQueryClient()
  /** O login tem algo na tela que se perderia se a plataforma abrisse agora. */
  const [held, setHeld] = useState(false)
  const me = useQuery({
    queryKey: queryKeys.me,
    queryFn: () => readMe(queryClient),
    enabled: !held,
    retry: false,
    staleTime: 60_000,
  })
  // Depois do login, o título é da aplicação: ele conta as sessões que esperam.
  const loggedIn = me.isSuccess
  const [again, setAgain] = useState(false)
  useLoginEnd()
  useEffect(() => {
    if (!loggedIn) {
      document.title = productName
    }
  }, [productName, loggedIn])

  // Ao voltar a esta aba, confere-se de novo: a tela do login fica, com o que a pessoa já preencheu
  // ou o código que ela foi buscar em outro aplicativo.
  const [signedOut, setSignedOut] = useState(false)
  const out = me.isPending ? signedOut : me.isError && isUnauthenticated(me.error)
  if (out !== signedOut) setSignedOut(out)

  if (out) return <LoginScreen ended={!!me.data} onHold={setHeld} />
  if (me.isPending) {
    return (
      <div className="flex h-svh flex-col items-center justify-center gap-4" aria-busy="true" aria-label="Carregando">
        <BrandMark className="size-8" />
        <Skeleton className="h-4 w-48" />
      </div>
    )
  }
  if (me.isError) {
    return <Unavailable productName={productName} onRetry={() => void me.refetch()} />
  }
  return (
    // Outra pessoa pode ter entrado neste navegador: a tela dela começa do zero.
    <MeContext.Provider key={me.data.id} value={me.data}>
      <LoginWatch entering={again} onEnterAgain={() => setAgain(true)} />
      {children}
      {again && <EnterAgain held={held} onHold={setHeld} onClose={() => setAgain(false)} />}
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
