import { useId } from "react"

import { OptionSelect } from "@/components/option-select"
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field"
import type { Sharing } from "@/lib/api"
import { formatDuration } from "@/lib/duration"
import { DRIVE_IDLE_TIMES, DRIVE_TIMES, effectiveSharing, SHARE_TIMES } from "@/lib/sharing"
import { PolicySwitch } from "./policy-switch"

const LEGEND = "Compartilhar e passar adiante"
const INTRO =
  "O dono convida alguém para ver uma sessão ao vivo e encerra quando quiser. " +
  "Segredos que aparecem na tela são vistos."
const NOW = "Restringir encerra na hora os convites e as ofertas que deixarem de valer."
const OUTSIDE = "Convidar quem é de fora do time"
const CHANGES = "Deixar mostrar as mudanças"
const CHANGES_HELP =
  "O dono escolhe quem, entre os convidados, também lê os commits e os diffs da sandbox inteira, com o que não foi commitado. Um arquivo novo fora do .gitignore, como um .env, aparece com as senhas dele."
const ATTACHMENTS = "Deixar mostrar os anexos"
const ATTACHMENTS_HELP =
  "O dono escolhe quem, entre os convidados, também baixa os arquivos enviados na sessão. Eles podem ter segredos, e o que foi baixado não volta."
const PREVIEW = "Deixar abrir o preview"
const PREVIEW_HELP =
  "O dono escolhe quem, entre os convidados, também usa a aplicação de uma porta. Ela roda com o que a sandbox alcança, " +
  "e a pessoa age nela como o dono agiria. Só vale onde o preview das sandboxes é permitido."
const DRIVE = "Deixar dar o controle"
const DRIVE_HELP =
  "O dono deixa quem acompanha digitar no terminal dele, por pouco tempo. Quem digita alcança os segredos da sandbox " +
  "e publica com as contas do dono. Só vale para quem divide um time com ele, e com ele na sessão."
const DRIVE_MAX = "Prazo máximo do controle"
const DRIVE_IDLE = "Espera pelo dono ausente"
const DRIVE_IDLE_HELP =
  "Se o dono passar este tempo sem usar a plataforma, o controle acaba, mesmo com a tela aberta. " +
  "Um minuto antes, a tela pergunta se ele ainda está ali."
const CHAT = "Deixar conversar pelo chat"
const CHAT_HELP =
  "O pedido e a resposta do agente vão para o serviço de chat, que os guarda fora da plataforma, e a pessoa responde por lá. " +
  "Desligado, vai só o aviso com o link. Vale também para o aviso no espaço do Google Chat."
const HANDOFF = "Deixar passar o trabalho adiante"
const HANDOFF_HELP =
  "O dono oferece o branch e um resumo, e a outra pessoa continua numa sandbox dela. Nada mais da sandbox vai junto."

/** Os prazos oferecidos e o que está em vigor, que pode ter vindo da API. */
const withTime = (offered: number[], current: number) => [...new Set([...offered, current])].sort((a, b) => a - b)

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
  const driveMax = policy.driveSeconds.value
  const driveIdle = policy.driveIdleSeconds.value
  const times = withTime(SHARE_TIMES, max)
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
              label={CHANGES}
              help={`${CHANGES_HELP} Cada time pode desligar.`}
              checked={policy.changes.value}
              disabled={disabled}
              onChange={(changes) => onChange({ ...sharing, changes })}
            />
            <PolicySwitch
              label={ATTACHMENTS}
              help={`${ATTACHMENTS_HELP} Cada time pode desligar.`}
              checked={policy.attachments.value}
              disabled={disabled}
              onChange={(attachments) => onChange({ ...sharing, attachments })}
            />
            <PolicySwitch
              label={PREVIEW}
              help={`${PREVIEW_HELP} Cada time pode desligar.`}
              checked={policy.preview.value}
              disabled={disabled}
              onChange={(preview) => onChange({ ...sharing, preview })}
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
            <PolicySwitch
              label={DRIVE}
              help={`${DRIVE_HELP} Cada time pode desligar.`}
              checked={policy.drive.value}
              disabled={disabled}
              onChange={(drive) => onChange({ ...sharing, drive })}
            />
            {policy.drive.value && (
              <Field>
                <FieldLabel htmlFor={`${id}-drive`}>{DRIVE_MAX}</FieldLabel>
                <div className="max-w-64">
                  <OptionSelect
                    id={`${id}-drive`}
                    disabled={disabled}
                    options={withTime(DRIVE_TIMES, driveMax).map((s) => ({
                      value: String(s),
                      label: formatDuration(s),
                    }))}
                    value={String(driveMax)}
                    onChange={(v) => onChange({ ...sharing, driveSeconds: Number(v) })}
                  />
                </div>
              </Field>
            )}
            {policy.drive.value && (
              <Field>
                <FieldLabel htmlFor={`${id}-idle`}>{DRIVE_IDLE}</FieldLabel>
                <div className="max-w-64">
                  <OptionSelect
                    id={`${id}-idle`}
                    disabled={disabled}
                    options={withTime(DRIVE_IDLE_TIMES, driveIdle).map((s) => ({
                      value: String(s),
                      label: formatDuration(s),
                    }))}
                    value={String(driveIdle)}
                    onChange={(v) => onChange({ ...sharing, driveIdleSeconds: Number(v) })}
                  />
                </div>
                <FieldDescription>{DRIVE_IDLE_HELP}</FieldDescription>
              </Field>
            )}
          </>
        )}
        <PolicySwitch
          label={CHAT}
          help={`${CHAT_HELP} Cada time pode desligar.`}
          checked={policy.chatContent.value}
          disabled={disabled}
          onChange={(chatContent) => onChange({ ...sharing, chatContent })}
        />
        <PolicySwitch
          label={HANDOFF}
          help={`${HANDOFF_HELP} Cada time pode desligar.`}
          checked={policy.handoff.value}
          disabled={disabled}
          onChange={(handoff) => onChange({ ...sharing, handoff })}
        />
        {(policy.watch.value || policy.handoff.value) && (
          <PolicySwitch
            label={OUTSIDE}
            help="Ligado, o dono convida pelo e-mail qualquer pessoa da plataforma, e pode passar o trabalho a ela. Cada time pode desligar no que é dele."
            checked={policy.outsideTeam.value}
            disabled={disabled}
            onChange={(outsideTeam) => onChange({ ...sharing, outsideTeam })}
          />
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
  /** Escolhe um prazo menor que o da organização. */
  const limit = (
    key: "maxSeconds" | "driveSeconds" | "driveIdleSeconds",
    label: string,
    offered: number[],
    help?: string
  ) => {
    const max = allowed[key].value
    return (
      <Field>
        <FieldLabel htmlFor={`${id}-${key}`}>{label}</FieldLabel>
        <div className="max-w-64">
          <OptionSelect
            id={`${id}-${key}`}
            disabled={disabled}
            options={[
              { value: INHERIT, label: `Da organização (${formatDuration(max)})` },
              ...withTime(offered, team[key] ?? max)
                .filter((s) => s < max)
                .map((s) => ({ value: String(s), label: formatDuration(s) })),
            ]}
            value={policy[key].origin === "team" ? String(policy[key].value) : INHERIT}
            onChange={(v) => onChange({ ...team, [key]: v === INHERIT ? undefined : Number(v) })}
          />
        </div>
        {help && <FieldDescription>{help}</FieldDescription>}
      </Field>
    )
  }
  const onOff = (
    key:
      "watch" | "suggest" | "changes" | "attachments" | "preview" | "handoff" | "outsideTeam" | "drive" | "chatContent",
    label: string,
    help: string
  ) => (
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
        {allowed.watch.value ? INTRO : "A organização não deixa compartilhar sessões."}{" "}
        {!allowed.handoff.value && "A organização não deixa passar o trabalho adiante. "}
        {(allowed.watch.value || allowed.handoff.value || allowed.chatContent.value) &&
          `O time só restringe o que a organização permite. ${NOW}`}
      </FieldDescription>
      <FieldGroup className="gap-4">
        {allowed.watch.value && onOff("watch", "Convidar para acompanhar", "Vale para as sandboxes deste time.")}
        {policy.watch.value && (
          <>
            {allowed.suggest.value &&
              onOff("suggest", "Deixar sugerir", "Desligado, quem é convidado só vê as sandboxes deste time.")}
            {allowed.changes.value && onOff("changes", CHANGES, CHANGES_HELP)}
            {allowed.attachments.value && onOff("attachments", ATTACHMENTS, ATTACHMENTS_HELP)}
            {allowed.preview.value && onOff("preview", PREVIEW, PREVIEW_HELP)}
            {limit("maxSeconds", "Prazo máximo do convite", SHARE_TIMES)}
            {allowed.drive.value && onOff("drive", DRIVE, DRIVE_HELP)}
            {policy.drive.value && limit("driveSeconds", DRIVE_MAX, DRIVE_TIMES)}
            {policy.drive.value && limit("driveIdleSeconds", DRIVE_IDLE, DRIVE_IDLE_TIMES, DRIVE_IDLE_HELP)}
          </>
        )}
        {allowed.chatContent.value && onOff("chatContent", CHAT, CHAT_HELP)}
        {allowed.handoff.value && onOff("handoff", HANDOFF, HANDOFF_HELP)}
        {(policy.watch.value || policy.handoff.value) &&
          allowed.outsideTeam.value &&
          onOff("outsideTeam", OUTSIDE, "Desligado, só quem é deste time acompanha ou recebe o que é dele.")}
      </FieldGroup>
    </FieldSet>
  )
}
