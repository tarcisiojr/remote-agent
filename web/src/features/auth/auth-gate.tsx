import { createContext, useContext, useEffect, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { LogInIcon, ServerOffIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { Skeleton } from "@/components/ui/skeleton"
import { api, isUnauthenticated, type Me } from "@/lib/api"
import { API_BASE } from "@/lib/api/http-api"
import { useProductName } from "./use-product-name"

const MeContext = createContext<Me | null>(null)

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
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.me(), retry: false, staleTime: 60_000 })
  // Depois do login, o título é da aplicação: ele conta as sessões que esperam.
  const loggedIn = me.isSuccess
  useEffect(() => {
    if (!loggedIn) {
      document.title = productName
    }
  }, [productName, loggedIn])

  if (me.isPending) {
    return (
      <div className="flex h-svh items-center justify-center" aria-busy="true" aria-label="Carregando">
        <Skeleton className="h-4 w-48" />
      </div>
    )
  }
  if (me.isError) {
    return isUnauthenticated(me.error) ? <LoginScreen /> : <Unavailable onRetry={() => void me.refetch()} />
  }
  return <MeContext.Provider value={me.data}>{children}</MeContext.Provider>
}

function LoginScreen() {
  const productName = useProductName()
  return (
    <main className="flex h-svh items-center justify-center p-6">
      <div className="flex w-full max-w-sm flex-col gap-6">
        <div className="flex flex-col gap-2">
          <h1 className="text-lg font-semibold">{productName}</h1>
          <p className="text-sm text-muted-foreground">
            Seus agentes de código rodando em ambientes da empresa. Entre com a conta corporativa para continuar.
          </p>
        </div>
        <Button
          nativeButton={false}
          render={<a href={`${API_BASE}/auth/login`} />}
          className="self-start pointer-coarse:h-11"
        >
          <LogInIcon data-icon="inline-start" />
          Entrar com SSO
        </Button>
      </div>
    </main>
  )
}

function Unavailable({ onRetry }: { onRetry: () => void }) {
  return (
    <Empty className="h-svh">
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
