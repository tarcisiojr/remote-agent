import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { ImageIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { api, type Trigger } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { printsChoice, printsOf, printsOptions, printsSummary } from "./prints"
import { triggerTitle } from "./trigger-title"

/** Deixa o agente publicar prints no MR da tarefa, com o aviso que quem liga precisa ler. */
export function PrintsField({
  id,
  className,
  github,
  value,
  onChange,
}: {
  id: string
  className?: string
  github: boolean
  value: string
  onChange: (value: string) => void
}) {
  return (
    <Field className={className}>
      <FieldLabel htmlFor={id}>Prints no MR</FieldLabel>
      <OptionSelect
        id={id}
        describedBy={`${id}-help`}
        options={printsOptions(value)}
        value={github ? "off" : value}
        onChange={onChange}
        disabled={github}
      />
      <FieldDescription id={`${id}-help`}>
        {github
          ? "O GitHub não tem uma API documentada para enviar imagens a um PR. Baixe o print na sessão e anexe na página do PR."
          : value === "off"
            ? "O agente tira prints, e quem é dono da sessão escolhe quais vão ao MR."
            : "O agente escolhe, entre os prints da própria sessão, os que mostram o resultado, e os publica num comentário. Só funciona se as regras de segurança deixarem."}
      </FieldDescription>
      {!github && value !== "off" && (
        <FieldDescription>
          <strong className="font-medium text-foreground">Ninguém olha a imagem antes.</strong> Ela pode mostrar senha,
          token ou dado de alguém, e nenhum filtro garante o contrário. Quem vê o repositório a vê; num público,
          qualquer pessoa. Apagar o print aqui não o tira do GitLab.
        </FieldDescription>
      )}
    </Field>
  )
}

/** Mostra se o agente publica prints, e deixa quem edita mudar. */
export function PrintsEditor({ trigger }: { trigger: Trigger }) {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [choice, setChoice] = useState("off")
  const save = useMutation({
    mutationFn: () => {
      const prints = printsOf(choice)
      return api.updateTrigger(trigger.id, prints ? { prints } : { printsOff: true })
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.triggers })
      setOpen(false)
    },
    onError: toastError("Não foi possível mudar a publicação de prints"),
  })
  const summary = printsSummary(trigger.prints)
  const github = trigger.provider === "github"
  if (!allows(trigger, "trigger:edit")) {
    return <p className="truncate text-xs text-muted-foreground">{summary}</p>
  }
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (next) setChoice(printsChoice(trigger.prints))
        setOpen(next)
      }}
    >
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="-ml-2 flex max-w-full justify-start px-2 font-sans font-normal text-muted-foreground pointer-coarse:h-11"
            aria-label={`${summary}: prints de ${triggerTitle(trigger)}`}
          >
            <ImageIcon data-icon="inline-start" />
            <span className="truncate">{summary}</span>
          </Button>
        }
      />
      <PopoverContent
        aria-label="Prints no MR"
        align="start"
        className="max-h-[var(--available-height)] w-[28rem] max-w-[calc(100vw-2rem)] overflow-y-auto"
      >
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate()
          }}
        >
          <PrintsField id={`prints-${trigger.id}`} github={github} value={choice} onChange={setChoice} />
          {!github && (
            <Button type="submit" size="sm" className="self-start pointer-coarse:h-11" disabled={save.isPending}>
              Salvar
            </Button>
          )}
        </form>
      </PopoverContent>
    </Popover>
  )
}
