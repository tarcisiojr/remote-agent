import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { LogOutIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useMe } from "@/features/auth/auth-gate"
import { api, type LoginPlace } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { LoadError } from "./load-error"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"

const MOMENT = new Intl.DateTimeFormat("pt-BR", { dateStyle: "short", timeStyle: "short" })
const failed = toastError("Não foi possível encerrar")
const ELSEWHERE =
  " Nos outros navegadores, a sua conta no provedor de login pode continuar aberta: quem usar um deles consegue entrar aqui sem a senha. Saia do provedor neles também."

/** Os navegadores em que a pessoa está conectada, e como sair deles. */
export function LoginsSection() {
  const queryClient = useQueryClient()
  const { local } = useMe()
  const places = useQuery({ queryKey: queryKeys.loginPlaces, queryFn: () => api.listLoginPlaces() })
  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.loginPlaces })
  const end = useMutation({
    mutationFn: (place: LoginPlace) => api.endLoginPlace(place.id),
    onSuccess: (_, place) => void toast.success(`Login encerrado: ${deviceOf(place)}`),
    onError: failed,
    onSettled: refresh,
  })
  const endOthers = useMutation({
    mutationFn: () => api.endLoginPlaces(true),
    onSuccess: () => void toast.success("Os outros logins foram encerrados"),
    onError: failed,
    onSettled: refresh,
  })
  const endAll = useMutation({
    mutationFn: () => api.endLoginPlaces(false),
    onSuccess: ({ logoutUrl }) => window.location.assign(logoutUrl || "/"),
    onError: failed,
  })
  const busy = end.isPending || endOthers.isPending || endAll.isPending
  const others = places.data?.some((p) => !p.current)

  return (
    <SettingsSection
      id="logins"
      title="Onde você está conectado"
      description="Os navegadores em que você entrou e ainda pode usar. De cada um, a plataforma guarda só o nome do navegador e do sistema, quando você entrou e quando usou por último: nem endereço IP, nem localização."
    >
      {places.isError && <LoadError what="os logins" error={places.error} onRetry={() => void places.refetch()} />}
      {places.isPending && <Skeleton className="h-24 w-full" />}
      {places.data && (
        <SettingsGroupBlock
          title="Navegadores"
          action={
            others && (
              <Button
                variant="outline"
                size="sm"
                className="pointer-coarse:h-11"
                disabled={busy}
                onClick={() => endOthers.mutate()}
              >
                Sair dos outros
              </Button>
            )
          }
        >
          <ul className="flex flex-col divide-y divide-border border-y border-border">
            {places.data.map((p) => (
              <PlaceRow key={p.id} place={p} disabled={busy} onEnd={() => end.mutate(p)} />
            ))}
          </ul>
          <p className="max-w-[65ch] text-sm text-pretty text-muted-foreground">
            Ao sair de um navegador, os terminais e previews abertos nele fecham. Os agentes continuam nas sandboxes, e
            os seus tokens de API e as contas de chat ligadas continuam valendo.
          </p>
          <ConfirmDeleteButton
            label="Sair de todos os navegadores"
            title="Sair de todos os navegadores?"
            description={`Você sai também deste, e entra de novo para continuar. Os agentes continuam nas sandboxes.${local ? "" : ELSEWHERE}`}
            confirmLabel="Sair de todos"
            icon={<LogOutIcon data-icon="inline-start" />}
            text="Sair de todos"
            className="-ml-2 self-start"
            disabled={busy}
            onConfirm={() => endAll.mutate()}
          />
        </SettingsGroupBlock>
      )}
    </SettingsSection>
  )
}

const deviceOf = (place: LoginPlace) => place.device || "Navegador desconhecido"

function PlaceRow({ place, disabled, onEnd }: { place: LoginPlace; disabled: boolean; onEnd: () => void }) {
  const device = deviceOf(place)
  return (
    <li className="flex items-center gap-3 py-2.5">
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-sm">
          <span className="min-w-0 truncate font-medium">{device}</span>
          {place.current && <Badge variant="secondary">este navegador</Badge>}
        </div>
        <p className="text-xs text-pretty text-muted-foreground">
          Usado {formatRelative(new Date(place.lastSeenAt), new Date())}. Entrou em{" "}
          {MOMENT.format(new Date(place.createdAt))}, vale até {MOMENT.format(new Date(place.endsAt))}.
        </p>
      </div>
      {!place.current && (
        <Button
          variant="ghost"
          size="sm"
          className="pointer-coarse:h-11"
          aria-label={`Sair de ${device}, em que entrou em ${MOMENT.format(new Date(place.createdAt))}`}
          disabled={disabled}
          onClick={onEnd}
        >
          Sair
        </Button>
      )}
    </li>
  )
}
