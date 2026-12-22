import { useId } from "react"

import { OptionSelect } from "@/components/option-select"
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field"
import type { Sharing } from "@/lib/api"
import { formatDuration } from "@/lib/duration"
import { effectiveSharing, SHARE_TIMES } from "@/lib/sharing"
import { PolicySwitch } from "./policy-switch"

const LEGEND = "Compartilhar sessões"
const INTRO =
  "O dono convida alguém para ver uma sessão ao vivo, sem digitar, e encerra quando quiser. " +
  "Segredos que aparecem na tela são vistos."
const NOW = "Restringir encerra na hora os convites que deixarem de valer."

/** O que toda a organização permite compartilhar. */
export function OrganizationSharing({
  sharing = {},
  disabled,
  onChange,
}: {
  sharing?: Sharing
  disabled: boolean
  onChange: (sharing: Sharing) => void
}) {
  const id = useId()
  const policy = effectiveSharing(sharing)
  const max = policy.maxSeconds.value
  const times = [...new Set([...SHARE_TIMES, max])].sort((a, b) => a - b)
  return (
    <FieldSet className="max-w-xl">
      <FieldLegend variant="label">{LEGEND}</FieldLegend>
      <FieldDescription>
        {INTRO} {NOW}
      </FieldDescription>
      <FieldGroup className="gap-4">
        <PolicySwitch
          label="Convidar para acompanhar"
          help="Cada convite é de uma sessão só, tem prazo e fica na auditoria. Cada time pode desligar."
          checked={policy.watch.value}
          disabled={disabled}
          onChange={(watch) => onChange({ ...sharing, watch })}
        />
        {policy.watch.value && (
          <>
            <PolicySwitch
              label="Deixar sugerir"
              help="O convite pode deixar a pessoa escrever sugestões. Nada chega ao agente sem o dono aceitar. Cada time pode desligar."
              checked={policy.suggest.value}
              disabled={disabled}
              onChange={(suggest) => onChange({ ...sharing, suggest })}
            />
            <PolicySwitch
              label="Convidar quem é de fora do time"
              help="Ligado, o dono convida pelo e-mail qualquer pessoa da plataforma. Cada time pode desligar no que é dele."
              checked={policy.outsideTeam.value}
              disabled={disabled}
              onChange={(outsideTeam) => onChange({ ...sharing, outsideTeam })}
            />
            <Field>
              <FieldLabel htmlFor={id}>Prazo máximo do convite</FieldLabel>
              <div className="max-w-64">
                <OptionSelect
                  id={id}
                  disabled={disabled}
                  options={times.map((s) => ({ value: String(s), label: formatDuration(s) }))}
                  value={String(max)}
                  onChange={(v) => onChange({ ...sharing, maxSeconds: Number(v) })}
                />
              </div>
            </Field>
          </>
        )}
      </FieldGroup>
    </FieldSet>
  )
}

const INHERIT = "inherit"

/** O que o time restringe do que a organização permite. */
export function TeamSharing({
  organization = {},
  team = {},
  disabled,
  onChange,
}: {
  organization?: Sharing
  team?: Sharing
  disabled: boolean
  onChange: (sharing: Sharing) => void
}) {
  const id = useId()
  const allowed = effectiveSharing(organization)
  const policy = effectiveSharing(organization, team)
  const max = allowed.maxSeconds.value
  const times = SHARE_TIMES.filter((s) => s < max)
  if (team.maxSeconds !== undefined && team.maxSeconds < max && !times.includes(team.maxSeconds)) {
    times.push(team.maxSeconds)
    times.sort((a, b) => a - b)
  }
  const onOff = (key: "watch" | "suggest" | "outsideTeam", label: string, help: string) => (
    <Field>
      <FieldLabel htmlFor={`${id}-${key}`}>{label}</FieldLabel>
      <div className="max-w-64">
        <OptionSelect
          id={`${id}-${key}`}
          disabled={disabled}
          options={[
            { value: INHERIT, label: "Da organização (ligado)" },
            { value: "off", label: "Desligado" },
          ]}
          value={team[key] === false ? "off" : INHERIT}
          onChange={(v) => onChange({ ...team, [key]: v === INHERIT ? undefined : false })}
        />
      </div>
      <FieldDescription>{help}</FieldDescription>
    </Field>
  )
  return (
    <FieldSet className="max-w-xl">
      <FieldLegend variant="label">{LEGEND}</FieldLegend>
      <FieldDescription>
        {allowed.watch.value
          ? `${INTRO} O time só restringe o que a organização permite. ${NOW}`
          : "A organização não deixa compartilhar sessões."}
      </FieldDescription>
      {allowed.watch.value && (
        <FieldGroup className="gap-4">
          {onOff("watch", "Convidar para acompanhar", "Vale para as sandboxes deste time.")}
          {policy.watch.value && (
            <>
              {allowed.suggest.value &&
                onOff("suggest", "Deixar sugerir", "Desligado, quem é convidado só vê as sandboxes deste time.")}
              {allowed.outsideTeam.value &&
                onOff(
                  "outsideTeam",
                  "Convidar quem é de fora do time",
                  "Desligado, só quem é deste time acompanha as sandboxes dele."
                )}
              <Field>
                <FieldLabel htmlFor={`${id}-max`}>Prazo máximo do convite</FieldLabel>
                <div className="max-w-64">
                  <OptionSelect
                    id={`${id}-max`}
                    disabled={disabled}
                    options={[
                      { value: INHERIT, label: `Da organização (${formatDuration(max)})` },
                      ...times.map((s) => ({ value: String(s), label: formatDuration(s) })),
                    ]}
                    value={policy.maxSeconds.origin === "team" ? String(policy.maxSeconds.value) : INHERIT}
                    onChange={(v) => onChange({ ...team, maxSeconds: v === INHERIT ? undefined : Number(v) })}
                  />
                </div>
              </Field>
            </>
          )}
        </FieldGroup>
      )}
    </FieldSet>
  )
}
