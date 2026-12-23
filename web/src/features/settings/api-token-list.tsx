import { useMutation, useQueryClient } from "@tanstack/react-query"
import { CircleXIcon, ClockAlertIcon, LogInIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "@/components/ui/badge"
import { api, type ApiToken } from "@/lib/api"
import { describeScopes, lastUse, tokenExpiry } from "@/lib/api-tokens"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { DuplicateButton } from "./duplicate/row-menu"

/** Tokens de API com o que cada um pode; `showOwner` diz de quem é. */
export function ApiTokenList({
  tokens,
  showOwner,
  onDuplicate,
}: {
  tokens: ApiToken[]
  showOwner?: boolean
  /** Só na lista da própria pessoa: ninguém cria um token no nome de outra. */
  onDuplicate?: (token: ApiToken, from: HTMLElement) => void
}) {
  const queryClient = useQueryClient()
  const revoke = useMutation({
    mutationFn: (token: ApiToken) => api.revokeApiToken(token.id),
    onSuccess: (_, token) => {
      toast.success(`Token ${token.name} revogado`)
      return queryClient.invalidateQueries({ queryKey: queryKeys.apiTokens })
    },
    onError: toastError("Não foi possível revogar"),
  })
  return (
    <ul className="flex flex-col divide-y divide-border border-y border-border">
      {tokens.map((t) => (
        <TokenRow
          key={t.id}
          token={t}
          showOwner={showOwner}
          revoking={revoke.isPending}
          onRevoke={() => revoke.mutate(t)}
          onDuplicate={onDuplicate && ((from) => onDuplicate(t, from))}
        />
      ))}
    </ul>
  )
}

interface TokenRowProps {
  token: ApiToken
  showOwner?: boolean
  revoking: boolean
  onRevoke: () => void
  onDuplicate?: (from: HTMLElement) => void
}

function TokenRow({ token, showOwner, revoking, onRevoke, onDuplicate }: TokenRowProps) {
  const expiry = tokenExpiry(token)
  const scopes = describeScopes(token.scopes)
  return (
    <li className="flex items-start gap-3 py-2.5">
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-sm">
          <span className="min-w-0 truncate font-medium">{token.name}</span>
          <span className="shrink-0 font-mono text-xs text-muted-foreground">rat_…{token.hint}</span>
          {expiry.state === "expired" && (
            <Badge variant="destructive">
              <CircleXIcon />
              vencido
            </Badge>
          )}
          {token.needsLogin && expiry.state !== "expired" && (
            <Badge variant="outline">
              <LogInIcon />
              parado até {showOwner ? "a pessoa" : "você"} entrar de novo
            </Badge>
          )}
          {expiry.state === "soon" && (
            <Badge variant="outline">
              <ClockAlertIcon />
              {expiry.text}
            </Badge>
          )}
        </div>
        {showOwner && (
          <p className="truncate text-xs text-muted-foreground">
            {token.owner} · {token.ownerEmail}
          </p>
        )}
        <p className="text-xs text-pretty text-muted-foreground">
          Pode {scopes}. {capitalize(lastUse(token))}
          {expiry.state !== "soon" && `, ${expiry.text}`}.
        </p>
      </div>
      {onDuplicate && <DuplicateButton name={token.name} onDuplicate={onDuplicate} />}
      <ConfirmDeleteButton
        className={onDuplicate ? "-ml-2" : undefined}
        label={showOwner ? `Revogar ${token.name}, de ${token.owner}` : `Revogar ${token.name}`}
        title={`Revogar ${token.name}?`}
        description="O que usa este token para de funcionar no próximo pedido. Não dá para desfazer; se precisar, crie outro."
        confirmLabel="Revogar"
        disabled={revoking}
        onConfirm={onRevoke}
      />
    </li>
  )
}

function capitalize(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1)
}
