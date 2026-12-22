import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { MessageSquareIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { api, type Trigger, type TriggerListen } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { cn } from "@/lib/utils"
import { DEFAULT_MENTION, LISTEN_OPTIONS, listenSummary } from "./listen"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Escolhe o que aciona o agente e, se for o caso, a marca dos comentários. */
export function ListenField({
  id,
  className,
  listen,
  mention,
  onListen,
  onMention,
}: {
  id: string
  className?: string
  listen: TriggerListen
  mention: string
  onListen: (listen: TriggerListen) => void
  onMention: (mention: string) => void
}) {
  return (
    <div className={cn("flex flex-col gap-4", className)}>
      <Field>
        <FieldLabel htmlFor={id}>O que chega ao agente</FieldLabel>
        <Select items={LISTEN_OPTIONS} value={listen} onValueChange={(v) => v && onListen(v as TriggerListen)}>
          <SelectTrigger id={id} className="w-full pointer-coarse:h-11">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {LISTEN_OPTIONS.map((o) => (
                <SelectItem key={o.value} value={o.value}>
                  {o.label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        <FieldDescription>{LISTEN_OPTIONS.find((o) => o.value === listen)?.help}</FieldDescription>
      </Field>
      {listen === "mention" && (
        <Field>
          <FieldLabel htmlFor={`${id}-mention`}>Marca</FieldLabel>
          <Input
            id={`${id}-mention`}
            className="font-mono pointer-coarse:h-11"
            maxLength={40}
            placeholder={DEFAULT_MENTION}
            autoCapitalize="none"
            spellCheck={false}
            value={mention}
            onChange={(e) => onMention(e.target.value)}
          />
          <FieldDescription>
            Uma palavra no começo do comentário, como {DEFAULT_MENTION} ou @agente. Evite o @ de um usuário que existe.
          </FieldDescription>
        </Field>
      )}
    </div>
  )
}

/** Mostra o que aciona o gatilho e deixa o dono mudar sem refazer o webhook. */
export function ListenEditor({ trigger, title }: { trigger: Trigger; title: string }) {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [listen, setListen] = useState(trigger.listen)
  const [mention, setMention] = useState("")
  const save = useMutation({
    mutationFn: () => api.updateTrigger(trigger.id, { listen, mention: mention.trim() }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.triggers })
      setOpen(false)
    },
    onError: toastError("Não foi possível mudar o que aciona o agente"),
  })
  if (!allows(trigger, "trigger:edit")) {
    return <p className="truncate text-xs text-muted-foreground">{listenSummary(trigger)}</p>
  }
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (next) {
          setListen(trigger.listen)
          setMention(trigger.mention || DEFAULT_MENTION)
        }
        setOpen(next)
      }}
    >
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="-ml-2 flex max-w-full justify-start px-2 font-sans font-normal text-muted-foreground pointer-coarse:h-11"
            aria-label={`O que chega ao agente em ${title}`}
          >
            <MessageSquareIcon data-icon="inline-start" />
            <span className="truncate">{listenSummary(trigger)}</span>
          </Button>
        }
      />
      <PopoverContent aria-label="Quem pode acionar" align="start" className="w-[28rem] max-w-[calc(100vw-2rem)]">
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate()
          }}
        >
          <ListenField
            id={`listen-${trigger.id}`}
            listen={listen}
            mention={mention}
            onListen={setListen}
            onMention={setMention}
          />
          <Button type="submit" size="sm" className="self-start pointer-coarse:h-11" disabled={save.isPending}>
            Salvar
          </Button>
        </form>
      </PopoverContent>
    </Popover>
  )
}
