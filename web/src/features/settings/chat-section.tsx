import { useId, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CheckIcon, CircleDashedIcon, PauseIcon, TriangleAlertIcon, type LucideIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { api, type ChatChannel } from "@/lib/api"
import { CHAT_SETUP, chatHealth, type ChatHealth } from "@/lib/chat"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { cn } from "@/lib/utils"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { CopyRow } from "./copy-row"
import { LoadError } from "./load-error"
import type { SettingsSectionId } from "./sections"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"

const HEALTH: Record<ChatHealth, { icon: LucideIcon; className?: string }> = {
  off: { icon: CircleDashedIcon },
  paused: { icon: PauseIcon },
  failing: { icon: TriangleAlertIcon, className: "text-warning" },
  waiting: { icon: CircleDashedIcon },
  ok: { icon: CheckIcon, className: "text-success" },
}

/** Os serviços de chat da organização; só para quem administra. */
export function ChatSection({ onOpen }: { onOpen: (section: SettingsSectionId) => void }) {
  const channels = useQuery({
    queryKey: queryKeys.chatChannels,
    queryFn: () => api.listChatChannels(),
    refetchInterval: 15_000,
  })
  return (
    <SettingsSection
      id="chat"
      title="Chat"
      description="Cada pessoa liga a própria conta e recebe, em mensagem direta, o aviso de que um agente precisa dela. Com a regra ligada, ela também conversa com o agente pelo chat."
    >
      {channels.isPending && <Skeleton className="h-40 w-full" />}
      {channels.isError && (
        <LoadError what="os canais de chat" error={channels.error} onRetry={() => void channels.refetch()} />
      )}
      {channels.data && (
        <div className="flex flex-col gap-8">
          <p className="max-w-[65ch] text-sm">
            De fábrica, vai só o aviso com o link: o que se conversa nas sessões não sai para o chat.{" "}
            <Button variant="link" className="h-auto p-0 pointer-coarse:min-h-11" onClick={() => onOpen("teams")}>
              Mudar a regra em Times
            </Button>
          </p>
          {channels.data.map((c) => (
            <Channel key={c.service} channel={c} />
          ))}
        </div>
      )}
    </SettingsSection>
  )
}

function Channel({ channel }: { channel: ChatChannel }) {
  const id = useId()
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState(false)
  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.chat })
  const setup = CHAT_SETUP[channel.service]
  const { health, text, help } = chatHealth(channel)
  const { icon: Icon, className } = HEALTH[health]
  const toggle = useMutation({
    mutationFn: (enabled: boolean) => api.setChatChannel(channel.service, { enabled }),
    onSuccess: refresh,
    onError: toastError("Não foi possível mudar o canal"),
  })
  const test = useMutation({
    mutationFn: () => api.testChatChannel(channel.service),
    onSuccess: () => toast.success("Os segredos valem", { description: `O ${channel.name} reconheceu o app.` }),
    onError: toastError("O teste falhou"),
    onSettled: refresh,
  })
  const remove = useMutation({
    mutationFn: () => api.deleteChatChannel(channel.service),
    onSuccess: refresh,
    onError: toastError("Não foi possível remover o canal"),
  })
  return (
    <SettingsGroupBlock title={channel.name}>
      <div className="flex max-w-2xl flex-col gap-4">
        <div className="flex flex-col gap-1 text-sm">
          <span className="flex items-center gap-1.5">
            <Icon aria-hidden className={cn("size-4 shrink-0 text-muted-foreground", className)} />
            {text}
          </span>
          {help && <span className="text-muted-foreground">{help}</span>}
        </div>
        {channel.configured && (
          <>
            <Field orientation="horizontal">
              <FieldContent>
                <FieldLabel htmlFor={`${id}-on`}>Canal ligado</FieldLabel>
                <FieldDescription>
                  App {channel.app}. {people(channel.people)}
                </FieldDescription>
              </FieldContent>
              <Switch
                id={`${id}-on`}
                checked={toggle.isPending ? toggle.variables : channel.enabled}
                disabled={toggle.isPending}
                onCheckedChange={(on) => toggle.mutate(on)}
              />
            </Field>
            <div className="flex flex-col gap-2">
              <CopyRow label="Endereço" value={channel.endpoint} />
              <p className="max-w-[65ch] text-sm text-muted-foreground">{setup.after}</p>
            </div>
          </>
        )}
        {channel.configured && !editing && (
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={test.isPending}
              onClick={() => test.mutate()}
            >
              {test.isPending && <Spinner data-icon="inline-start" />}
              Testar
            </Button>
            <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setEditing(true)}>
              Trocar segredos
            </Button>
            <ConfirmDeleteButton
              label={`Remover o canal do ${channel.name}`}
              text="Remover"
              className=""
              disabled={remove.isPending}
              title={`Remover o canal do ${channel.name}?`}
              description="Os segredos são apagados e todas as contas ligadas são desfeitas. Cada pessoa precisará ligar a dela de novo."
              confirmLabel="Remover"
              onConfirm={() => remove.mutate()}
            />
          </div>
        )}
        {(!channel.configured || editing) && (
          <SecretsForm
            channel={channel}
            onCancel={editing ? () => setEditing(false) : undefined}
            onSaved={async () => {
              setEditing(false)
              await refresh()
            }}
          />
        )}
      </div>
    </SettingsGroupBlock>
  )
}

const people = (n: number) =>
  n === 0 ? "Ninguém ligou a conta ainda." : n === 1 ? "1 pessoa ligou a conta." : `${n} pessoas ligaram a conta.`

function SecretsForm({
  channel,
  onSaved,
  onCancel,
}: {
  channel: ChatChannel
  onSaved: () => Promise<void>
  onCancel?: () => void
}) {
  const id = useId()
  const [values, setValues] = useState<Record<string, string>>({})
  const setup = CHAT_SETUP[channel.service]
  const filled = Object.fromEntries(Object.entries(values).filter(([, v]) => v.trim()))
  const count = Object.keys(filled).length
  const save = useMutation({
    mutationFn: () =>
      api.setChatChannel(channel.service, { enabled: channel.enabled || !channel.configured, secrets: filled }),
    onSuccess: onSaved,
    onError: toastError(`O ${channel.name} não aceitou`),
  })
  return (
    <form
      className="max-w-xl"
      onSubmit={(e) => {
        e.preventDefault()
        save.mutate()
      }}
    >
      <FieldGroup>
        <p className="text-sm text-muted-foreground">
          {channel.configured
            ? "Preencha só o que mudou. Com os segredos de outro app, todas as contas ligadas são desfeitas."
            : setup.before}
        </p>
        {setup.secrets.map((s, i) => {
          const Control = s.long ? Textarea : Input
          return (
            <Field key={s.name}>
              <FieldLabel htmlFor={`${id}-${s.name}`}>{s.label}</FieldLabel>
              <Control
                id={`${id}-${s.name}`}
                {...(s.long ? { rows: 4, spellCheck: false } : { type: "password" })}
                // Quem abriu a troca perdeu o botão de vista: o foco segue para o primeiro campo.
                autoFocus={channel.configured && i === 0}
                autoComplete="off"
                aria-describedby={`${id}-${s.name}-help`}
                className={cn("font-mono", s.long && "max-h-40 resize-none")}
                value={values[s.name] ?? ""}
                onChange={(e: { target: { value: string } }) => setValues({ ...values, [s.name]: e.target.value })}
              />
              <FieldDescription id={`${id}-${s.name}-help`}>{s.help}</FieldDescription>
            </Field>
          )
        })}
        <div className="flex flex-wrap gap-2">
          <Button
            type="submit"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={save.isPending || (channel.configured ? count === 0 : count < setup.secrets.length)}
          >
            {save.isPending && <Spinner data-icon="inline-start" />}
            {channel.configured ? "Conferir e trocar" : "Conferir e ligar"}
          </Button>
          {onCancel && (
            <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onCancel}>
              Cancelar
            </Button>
          )}
        </div>
      </FieldGroup>
    </form>
  )
}
