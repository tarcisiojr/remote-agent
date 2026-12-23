import { useId } from "react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import type { Playbook } from "@/lib/api"
import { levelLabel } from "@/lib/profiles"
import { PlaybookFields } from "./playbook-fields"
import type { PlaybookPrompt } from "./use-playbooks"

const NONE = "none"

/** Escolher um pedido pronto, preencher e ler o texto antes de ele ir para o agente. */
export function PlaybookPromptField({
  prompt,
  note = "",
  onChosen,
}: {
  prompt: PlaybookPrompt
  /** O que acontece com o pedido depois de criar. */
  note?: string
  /** Para aproveitar o que o playbook sugere. */
  onChosen?: (playbook: Playbook) => void
}) {
  const id = useId()
  const { query, list, chosen, text, missing } = prompt
  if (query.isError) {
    return <FieldDescription>Não foi possível carregar os playbooks. Dá para continuar sem eles.</FieldDescription>
  }
  if (list.length === 0) return null
  return (
    <>
      <Field>
        <FieldLabel htmlFor={id}>Playbook</FieldLabel>
        <OptionSelect
          id={id}
          options={[
            { value: NONE, label: "Nenhum" },
            ...list.map((p) => ({ value: p.id, label: p.name, group: levelLabel(p.level) })),
          ]}
          value={chosen?.id ?? NONE}
          onChange={(v) => {
            const playbook = prompt.choose(v)
            if (playbook) onChosen?.(playbook)
          }}
        />
        <FieldDescription>
          {chosen ? chosen.description : "Opcional. Um pedido pronto, com que o agente começa."}
        </FieldDescription>
      </Field>
      {chosen && <PlaybookFields id={id} playbook={chosen.playbook} values={prompt.values} onValue={prompt.setValue} />}
      {chosen && text === null && (
        <Field>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={missing.length > 0 || prompt.pending}
            onClick={prompt.show}
          >
            {prompt.pending && <Spinner data-icon="inline-start" />}
            Ver o pedido pronto
          </Button>
          {prompt.error ? (
            <FieldError>{prompt.error.message}</FieldError>
          ) : (
            <FieldDescription>
              {missing.length > 0
                ? `Falta preencher: ${missing.map((f) => f.label).join(", ")}.`
                : "Leia o texto antes de criar."}
            </FieldDescription>
          )}
        </Field>
      )}
      {chosen && text !== null && (
        <Field>
          <FieldLabel htmlFor={`${id}-text`}>Pedido que o agente recebe</FieldLabel>
          <Textarea
            id={`${id}-text`}
            // Quem pediu para ver o texto segue dele: o botão saiu da tela.
            autoFocus={chosen.playbook.fields.length > 0}
            className="max-h-60 min-h-32"
            maxLength={8000}
            value={text}
            onChange={(e) => prompt.setText(e.target.value)}
          />
          <FieldDescription>{note} Dá para mudar o texto só desta vez. Mexer num campo acima o refaz.</FieldDescription>
        </Field>
      )}
    </>
  )
}
