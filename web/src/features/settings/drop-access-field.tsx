import { useQuery } from "@tanstack/react-query"

import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

/** O que age pela pessoa sem o login dela, e que ela pode apagar com a senha. */
export interface StandingAccess {
  tokens: boolean
  chats: boolean
}

/** Se uma lista não vier, a opção aparece assim mesmo: é a chance de cortar um acesso. */
export function useStandingAccess(): StandingAccess {
  const tokens = useQuery({ queryKey: queryKeys.myApiTokens, queryFn: () => api.listApiTokens() })
  const chats = useQuery({ queryKey: queryKeys.chatAccounts, queryFn: () => api.listChatAccounts() })
  return {
    tokens: tokens.isError || (tokens.data?.length ?? 0) > 0,
    chats: chats.isError || !!chats.data?.items.some((a) => a.linked),
  }
}

interface DropAccessFieldProps {
  id: string
  access: StandingAccess
  checked: boolean
  onChange: (checked: boolean) => void
  /** Por que marcar, antes do que a outra pessoa pode ter feito. */
  why: string
}

/** A opção de cortar também os tokens de API e as contas de chat. */
export function DropAccessField({ id, access, checked, onChange, why }: DropAccessFieldProps) {
  const { tokens, chats } = access
  if (!tokens && !chats) return null
  const label = !chats
    ? "Apagar também os meus tokens de API"
    : tokens
      ? "Apagar também os meus tokens de API e desligar as minhas contas de chat"
      : "Desligar também as minhas contas de chat"
  const theirs = !chats
    ? "criado um token"
    : tokens
      ? "criado um token ou ligado a conta de chat dela"
      : "ligado a conta de chat dela"
  return (
    <Field orientation="horizontal">
      <Checkbox id={id} checked={checked} onCheckedChange={onChange} />
      <FieldContent>
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        <FieldDescription>
          {why} Marque se outra pessoa pode ter usado a sua senha: ela pode ter {theirs}.
          {tokens && " Os scripts que usam os seus tokens param."}
        </FieldDescription>
      </FieldContent>
    </Field>
  )
}

/** O que contar depois de cortar. */
export function droppedText({ tokens, chats }: StandingAccess) {
  const gone = [tokens && "os seus tokens de API, apagados", chats && "as suas contas de chat, desligadas"].filter(
    Boolean
  )
  return `Os outros navegadores foram desconectados, e ${gone.join(", e ")}.`
}
