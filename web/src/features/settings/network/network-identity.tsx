import { useQuery } from "@tanstack/react-query"
import { TriangleAlertIcon } from "lucide-react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

/** Aparece só quando a plataforma não sabe de que sandbox é o tráfego. */
export function NetworkIdentityAlert() {
  const { data } = useQuery({
    queryKey: queryKeys.networkIdentity,
    queryFn: () => api.getNetworkIdentity(),
    refetchInterval: 60_000,
  })
  if (data?.state !== "failing") return null
  return (
    <Alert className="max-w-xl">
      <TriangleAlertIcon aria-hidden />
      <AlertTitle>O proxy não reconhece as sandboxes pela rede</AlertTitle>
      <AlertDescription>
        Listas por blueprint ficam indisponíveis, e as que já existem recusam tudo. Confira o CNI e se há NAT entre as
        sandboxes e o proxy.
      </AlertDescription>
    </Alert>
  )
}
