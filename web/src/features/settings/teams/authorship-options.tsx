import { useId, useState } from "react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import type { Authorship, AuthorshipPart } from "@/lib/api"
import { effectiveAuthorship, labelError } from "@/lib/authorship"
import { AuthorshipPreview } from "./authorship-preview"
import { PolicySwitch } from "./policy-switch"

const PARTS: { key: AuthorshipPart; label: string; help: string }[] = [
  {
    key: "commit",
    label: "Nos commits",
    help: "Linhas no fim da mensagem. O autor do commit continua sendo o dono da sandbox. Vale para as sessões que abrirem depois.",
  },
  { key: "mergeRequest", label: "Nos MRs e PRs", help: "Uma linha no fim da descrição." },
  { key: "comment", label: "Nos comentários", help: "Uma linha no fim do que o agente escreve na issue." },
  {
    key: "sessionLink",
    label: "Link da sessão",
    help: "No MR e nos avisos na issue. Só o dono abre a sessão, mas o endereço da plataforma aparece para quem lê o repositório.",
  },
]

const onOff = (on: boolean) => (on ? "ligado" : "desligado")

const INTRO =
  "Diz o que foi feito por um agente, sozinho ou com a pessoa. O que a pessoa faz pela tela não leva nada. Com a conta do time, MRs e commits saem sempre identificados."

/** O que toda a organização mostra no git, e se cada time pode mudar. */
export function OrganizationAuthorship({
  authorship = {},
  disabled,
  onChange,
}: {
  authorship?: Authorship
  disabled: boolean
  onChange: (authorship: Authorship) => void
}) {
  const policy = effectiveAuthorship(authorship)
  return (
    <FieldSet className="max-w-xl">
      <FieldLegend variant="label">Identificação do agente no git</FieldLegend>
      <FieldDescription>{INTRO}</FieldDescription>
      <FieldGroup className="gap-4">
        {PARTS.map(({ key, label, help }) => (
          <PolicySwitch
            key={key}
            label={label}
            help={help}
            checked={policy[key].value}
            disabled={disabled}
            onChange={(on) => onChange({ ...authorship, [key]: on })}
          />
        ))}
        <LabelForm
          key={policy.label.value}
          value={policy.label.value}
          disabled={disabled}
          onSave={(label) => onChange({ ...authorship, label })}
        />
        <PolicySwitch
          label="Cada time pode mudar"
          help="Desligado, os times seguem o que está aqui."
          checked={policy.teamsChange}
          disabled={disabled}
          onChange={(teamsChange) => onChange({ ...authorship, teamsChange })}
        />
      </FieldGroup>
      <AuthorshipPreview policy={policy} />
    </FieldSet>
  )
}

/** O que o time mostra no git: segue a organização ou, se ela deixar, escolhe. */
export function TeamAuthorship({
  organization = {},
  team = {},
  disabled,
  onChange,
}: {
  organization?: Authorship
  team?: Authorship
  disabled: boolean
  onChange: (authorship: Authorship) => void
}) {
  const id = useId()
  const inherited = effectiveAuthorship(organization)
  const policy = effectiveAuthorship(organization, team)
  return (
    <FieldSet className="max-w-xl">
      <FieldLegend variant="label">Identificação do agente no git</FieldLegend>
      <FieldDescription>
        {policy.teamsChange ? INTRO : "Este time segue a organização, que não deixa cada time mudar."}
      </FieldDescription>
      {policy.teamsChange && (
        <FieldGroup className="gap-4">
          {PARTS.map(({ key, label, help }) => (
            <Field key={key}>
              <FieldLabel htmlFor={`${id}-${key}`}>{label}</FieldLabel>
              <div className="max-w-64">
                <OptionSelect
                  id={`${id}-${key}`}
                  disabled={disabled}
                  options={[
                    { value: "inherit", label: `Da organização (${onOff(inherited[key].value)})` },
                    { value: "true", label: "Ligado" },
                    { value: "false", label: "Desligado" },
                  ]}
                  value={String(team[key] ?? "inherit")}
                  onChange={(v) => onChange({ ...team, [key]: v === "inherit" ? undefined : v === "true" })}
                />
              </div>
              <FieldDescription>{help}</FieldDescription>
            </Field>
          ))}
          <LabelForm
            key={policy.label.value}
            value={policy.label.value}
            disabled={disabled}
            onSave={(label) => onChange({ ...team, label })}
            onInherit={team.label === undefined ? undefined : () => onChange({ ...team, label: undefined })}
          />
        </FieldGroup>
      )}
      <AuthorshipPreview policy={policy} />
    </FieldSet>
  )
}

/** A label dos MRs. onInherit volta a usar a da organização. */
function LabelForm({
  value,
  disabled,
  onSave,
  onInherit,
}: {
  value: string
  disabled: boolean
  onSave: (label: string) => void
  onInherit?: () => void
}) {
  const id = useId()
  const [text, setText] = useState(value)
  const label = text.trim()
  const error = labelError(label)
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        if (label !== value && !error && !disabled) onSave(label)
      }}
    >
      <Field data-invalid={!!error}>
        <FieldLabel htmlFor={id}>Label nos MRs e PRs</FieldLabel>
        <FieldContent className="gap-2">
          <div className="flex flex-wrap gap-2">
            <Input
              id={id}
              autoComplete="off"
              placeholder="Nenhuma"
              aria-invalid={!!error}
              aria-describedby={`${id}-help`}
              className="w-64 max-w-full pointer-coarse:h-11"
              value={text}
              onChange={(e) => setText(e.target.value)}
            />
            <Button
              type="submit"
              variant="outline"
              className="pointer-coarse:h-11"
              disabled={label === value || !!error || disabled}
            >
              Salvar label
            </Button>
            {onInherit && (
              <Button
                type="button"
                variant="ghost"
                className="pointer-coarse:h-11"
                disabled={disabled}
                onClick={onInherit}
              >
                Usar a da organização
              </Button>
            )}
          </div>
          {error ? (
            <FieldError id={`${id}-help`}>{error}</FieldError>
          ) : (
            <FieldDescription id={`${id}-help`}>
              Vazia, nenhuma. Se o servidor recusar a label, o MR sai sem ela e o agente é avisado.
            </FieldDescription>
          )}
        </FieldContent>
      </Field>
    </form>
  )
}
