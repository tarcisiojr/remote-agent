import { useId, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { TriangleAlertIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { useMe } from "@/features/auth/auth-gate"
import { api, type Policy } from "@/lib/api"
import { formatDuration } from "@/lib/duration"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { looserThanFactory } from "@/lib/security"
import { ExceptionsBlock } from "../images/exceptions-block"
import { ImageCleanupBlock } from "../images/image-cleanup"
import { ImageStatus } from "../images/image-status"
import { LoadError } from "../load-error"
import type { SettingsSectionId } from "../sections"
import { SettingsGroupBlock, SettingsSection } from "../settings-section"
import { EditableRules } from "./editable-rules"
import { FixedProtections } from "./fixed-protections"
import { PolicyFileBlock } from "./policy-file-block"
import { RuleList, RuleRow } from "./rule-row"

const ORGANIZATION = "organization"

/** O que vale para os agentes, na organização ou num time, e de quem é cada valor. */
export function SecuritySection({ onOpen }: { onOpen: (section: SettingsSectionId) => void }) {
  const me = useMe()
  const id = useId()
  const manages = allows(me, "organization:manage")
  const teams = useQuery({ queryKey: queryKeys.teams, queryFn: () => api.listTeams() })
  const organization = useQuery({ queryKey: queryKeys.organization, queryFn: () => api.getOrganization() })
  const base = useQuery({ queryKey: queryKeys.policyOf(""), queryFn: () => api.getPolicy() })
  const [picked, setPicked] = useState<string>()
  const scope = picked ?? (manages ? ORGANIZATION : teams.data && (teams.data[0]?.id ?? ORGANIZATION))
  const team = teams.data?.find((t) => t.id === scope)
  const ofTeam = useQuery({
    queryKey: queryKeys.policyOf(team?.id ?? ""),
    queryFn: () => api.getPolicy(team?.id),
    enabled: !!team,
  })
  const all = [teams, organization, base, ofTeam]
  const failed = all.find((q) => q.error)?.error
  const policy = scope === ORGANIZATION ? base.data : ofTeam.data
  const looser = manages && scope === ORGANIZATION && policy ? looserThanFactory(policy) : []
  return (
    <SettingsSection
      id="security"
      title="Segurança"
      description="O que os agentes podem fazer, e quem decidiu. A organização escolhe, cada time só fecha mais, e ninguém muda uma regra só para si."
    >
      {failed && (
        <LoadError
          what="as regras"
          error={failed}
          onRetry={() => void Promise.all(all.filter((q) => q.isError).map((q) => q.refetch()))}
        />
      )}
      {!failed && !(teams.data && organization.data && base.data) && <Skeleton className="h-64 w-full" />}
      {!failed && teams.data && organization.data && base.data && scope && (
        <>
          <Field className="max-w-xs">
            <FieldLabel htmlFor={id}>Regras de</FieldLabel>
            <OptionSelect
              id={id}
              options={[
                { value: ORGANIZATION, label: `${organization.data.name} (organização)` },
                ...teams.data.map((t) => ({ value: t.id, label: t.name, group: "Times" })),
              ]}
              value={scope}
              onChange={setPicked}
            />
            {!manages && scope === ORGANIZATION && (
              <FieldDescription>Valem para o que é só seu. Num time, valem as regras dele.</FieldDescription>
            )}
          </Field>
          {looser.length > 0 && (
            <Alert role="note" className="max-w-3xl">
              <TriangleAlertIcon aria-hidden />
              <AlertTitle>Mais aberto do que numa instalação nova</AlertTitle>
              <AlertDescription>
                <ul className="flex list-disc flex-col gap-1 pl-4">
                  {looser.map((text) => (
                    <li key={text}>{text}</li>
                  ))}
                </ul>
              </AlertDescription>
            </Alert>
          )}
          {!policy && <Skeleton className="h-64 w-full" />}
          {policy && (
            <>
              {manages && scope === ORGANIZATION && <PolicyFileBlock onOpen={onOpen} />}
              <EditableRules
                key={scope}
                organization={organization.data}
                team={team}
                base={base.data}
                policy={policy}
                editable={team ? allows(team, "team:edit") : manages}
                counts={manages}
              />
              <ExceptionsBlock />
              {manages && scope === ORGANIZATION && <ImageStatus />}
              {manages && scope === ORGANIZATION && <ImageCleanupBlock />}
              <OtherRules policy={policy} onOpen={manages ? onOpen : undefined} />
            </>
          )}
          <FixedProtections />
        </>
      )}
    </SettingsSection>
  )
}

const ELSEWHERE: { id: SettingsSectionId; label: string }[] = [
  { id: "teams", label: "Repositórios liberados" },
  { id: "limits", label: "Tempos e limites" },
  { id: "network", label: "Rede" },
  { id: "access", label: "Acesso e tokens" },
]

/** As regras que se mudam em outra tela. */
function OtherRules({ policy, onOpen }: { policy: Policy; onOpen?: (section: SettingsSectionId) => void }) {
  const { maintainersEdit, webhooks, teamAccounts, personalTokens, boardMovers, sharing } = policy
  const accounts = teamAccounts.anyRepo.value ? "Permitidas, em qualquer repositório" : "Permitidas, com lista"
  const share = `${sharing.outsideTeam.value ? "Com qualquer pessoa" : "Só no time"}, por até ${formatDuration(sharing.maxSeconds.value)}`
  const invited = sharing.suggest.value ? `${share}. Quem é convidado pode sugerir.` : `${share}. Só para ver.`
  return (
    <SettingsGroupBlock
      title="Times e pessoas"
      action={
        onOpen && (
          <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => onOpen("teams")}>
            Mudar em Times
          </Button>
        )
      }
    >
      <RuleList>
        <RuleRow
          label="Maintainers agem no que é dos colegas"
          help="Retomar sandboxes, mudar e executar gatilhos e agendamentos, com a conta do dono."
          origin={maintainersEdit.origin}
        >
          <p className="text-sm">{maintainersEdit.value ? "Permitido" : "Proibido"}</p>
        </RuleRow>
        <RuleRow
          label="Contas de código do time"
          help="Um robô que os membros usam sem ver o token."
          origin={teamAccounts.enabled.origin}
        >
          <p className="text-sm">{teamAccounts.enabled.value ? accounts : "Proibidas"}</p>
        </RuleRow>
        <RuleRow
          label="Token pessoal nas contas de código"
          help="Proibido, a pessoa autoriza a plataforma na página do servidor. Os tokens que já existem continuam."
          origin={personalTokens.origin}
        >
          <p className="text-sm">{personalTokens.value ? "Permitido" : "Proibido"}</p>
        </RuleRow>
        <RuleRow
          label="Quem move cartões no quadro comanda o agente"
          help="O dono do gatilho ainda escolhe se aceita. O agente age com a conta do dono."
          origin={boardMovers.origin}
        >
          <p className="text-sm">{boardMovers.value ? "Permitido" : "Proibido"}</p>
        </RuleRow>
        <RuleRow
          label="Convidar para acompanhar uma sessão"
          help="Quem é convidado vê o terminal ao vivo, sem digitar. Uma sugestão só chega ao agente se o dono aceitar."
          origin={sharing.watch.origin}
        >
          <p className="text-sm">{sharing.watch.value ? invited : "Proibido"}</p>
        </RuleRow>
        <RuleRow
          label="Mostrar as mudanças a quem acompanha"
          help="O dono escolhe para quem. Mostra os commits e os diffs da sandbox inteira, com o que não foi commitado, só para ler."
          origin={sharing.watch.value ? sharing.changes.origin : sharing.watch.origin}
        >
          <p className="text-sm">{sharing.watch.value && sharing.changes.value ? "Permitido" : "Proibido"}</p>
        </RuleRow>
        <RuleRow
          label="Mostrar os anexos a quem acompanha"
          help="O dono escolhe para quem. Os arquivos enviados na sessão podem ser baixados, e podem ter segredos."
          origin={sharing.watch.value ? sharing.attachments.origin : sharing.watch.origin}
        >
          <p className="text-sm">{sharing.watch.value && sharing.attachments.value ? "Permitido" : "Proibido"}</p>
        </RuleRow>
        <RuleRow
          label="Abrir o preview a quem acompanha"
          help="O dono escolhe para quem e qual porta. A aplicação roda com o que a sandbox alcança, e a pessoa age nela como o dono agiria."
          origin={sharing.watch.value ? sharing.preview.origin : sharing.watch.origin}
        >
          <p className="text-sm">{sharing.watch.value && sharing.preview.value ? "Permitido" : "Proibido"}</p>
        </RuleRow>
        <RuleRow
          label="Dar o controle de uma sessão"
          help="Quem acompanha digita no terminal do dono, com as contas dele, por pouco tempo e com o dono presente."
          origin={sharing.watch.value ? sharing.drive.origin : sharing.watch.origin}
        >
          <p className="text-sm">
            {sharing.watch.value && sharing.drive.value
              ? `Só a quem é do time, por até ${formatDuration(sharing.driveSeconds.value)}. Acaba com o dono ${formatDuration(sharing.driveIdleSeconds.value)} sem usar a plataforma`
              : "Proibido"}
          </p>
        </RuleRow>
        <RuleRow
          label="Conversar com o agente pelo chat"
          help="O pedido e a resposta do agente saem para o serviço de chat. Proibido, vai só o aviso com o link."
          origin={sharing.chatContent.origin}
        >
          <p className="text-sm">{sharing.chatContent.value ? "Permitido, só ao dono da sessão" : "Proibido"}</p>
        </RuleRow>
        <RuleRow
          label="Passar o trabalho adiante"
          help="Vão o branch e um resumo. A outra pessoa continua numa sandbox dela, com as contas dela."
          origin={sharing.handoff.origin}
        >
          <p className="text-sm">
            {sharing.handoff.value ? (sharing.outsideTeam.value ? "A qualquer pessoa" : "Só no time") : "Proibido"}
          </p>
        </RuleRow>
        <RuleRow
          label="Webhooks levam o que é do time"
          help="Só se a organização ligou os webhooks."
          origin={webhooks.origin}
        >
          <p className="text-sm">{webhooks.value ? "Permitido" : "Proibido"}</p>
        </RuleRow>
      </RuleList>
      {onOpen && (
        <div className="flex flex-wrap items-center gap-x-1 text-sm text-muted-foreground">
          Também limitam os agentes:
          {ELSEWHERE.map((s) => (
            <Button
              key={s.id}
              variant="link"
              size="sm"
              className="px-1.5 pointer-coarse:h-11"
              onClick={() => onOpen(s.id)}
            >
              {s.label}
            </Button>
          ))}
        </div>
      )}
    </SettingsGroupBlock>
  )
}
