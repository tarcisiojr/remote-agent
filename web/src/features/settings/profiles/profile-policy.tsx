import { useState } from "react"
import { useMutation, useQuery } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { FieldGroup } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, type ProfilePolicy, type TeamProfilePolicy as TeamPolicy } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { CountField } from "../count-field"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"
import { HelpSwitch } from "./help-switch"
import { useRefreshProfiles } from "./use-refresh-profiles"

/** Regras da organização para todos os perfis. */
export function OrganizationProfilePolicy() {
  const policy = useQuery({ queryKey: queryKeys.profilePolicy, queryFn: () => api.getProfilePolicy() })
  return (
    <SettingsGroupBlock title="Regras da organização">
      {policy.isPending && <Skeleton className="h-40 w-full max-w-xl" />}
      {policy.isError && <LoadError what="as regras" error={policy.error} onRetry={() => void policy.refetch()} />}
      {policy.data && <PolicyForm key={JSON.stringify(policy.data)} policy={policy.data} />}
    </SettingsGroupBlock>
  )
}

function PolicyForm({ policy }: { policy: ProfilePolicy }) {
  const refresh = useRefreshProfiles()
  const [draft, setDraft] = useState(policy)
  const set = (to: Partial<ProfilePolicy>) => setDraft({ ...draft, ...to })
  const changed = JSON.stringify(draft) !== JSON.stringify(policy)
  const save = useMutation({
    mutationFn: () => api.setProfilePolicy(draft),
    onSuccess: refresh,
    onError: toastError("Não foi possível salvar as regras"),
  })
  return (
    <form
      aria-label="Regras dos perfis"
      className="flex max-w-xl flex-col gap-5"
      onSubmit={(e) => {
        e.preventDefault()
        if (changed) save.mutate()
      }}
    >
      <FieldGroup>
        <HelpSwitch
          id="policy-personal"
          label="Skills pessoais"
          help="Cada pessoa leva as próprias skills às sandboxes dela. Desligar não apaga as que existem."
          checked={draft.personalSkills}
          onChange={(personalSkills) => set({ personalSkills })}
        />
        <HelpSwitch
          id="policy-commands"
          label="Skills com scripts e comandos"
          help="Ligado, uma skill do time ou da organização pode rodar código com as contas e variáveis de quem a usa. Desligado, elas são recusadas ao salvar, e as que já existem deixam de ser entregues."
          checked={draft.commands}
          onChange={(commands) => set({ commands })}
        />
        <HelpSwitch
          id="policy-playbooks"
          label="Playbooks pessoais"
          help="Cada pessoa guarda pedidos prontos só dela. Desligar não apaga os que existem nem para o que já roda com eles."
          checked={draft.personalPlaybooks}
          onChange={(personalPlaybooks) => set({ personalPlaybooks })}
        />
        <HelpSwitch
          id="policy-mcp"
          label="Servidores MCP pessoais"
          help="Cada pessoa cadastra os próprios, com a credencial dela, para as sandboxes dela. Os da organização e dos times não dependem disto."
          checked={draft.personalMcp}
          onChange={(personalMcp) => set({ personalMcp })}
        />
        <HelpSwitch
          id="policy-mcp-logins"
          label="Servidores MCP com o login de cada pessoa"
          help="Cada pessoa entra com a própria conta (OAuth), e os agentes dela agem ali em nome dela. O token fica na plataforma e não chega à sandbox. Desligar corta na hora também os que já existem."
          checked={draft.mcpLogins}
          onChange={(mcpLogins) => set({ mcpLogins })}
        />
        <CountField
          id="policy-skills"
          label="Skills por perfil"
          max={100}
          value={draft.maxSkills}
          onChange={(maxSkills) => set({ maxSkills })}
        >
          O nome e a descrição de cada uma ocupam o contexto de toda sessão.
        </CountField>
        <CountField
          id="policy-max-playbooks"
          label="Playbooks por perfil"
          max={200}
          value={draft.maxPlaybooks}
          onChange={(maxPlaybooks) => set({ maxPlaybooks })}
        >
          Não vão para as sandboxes, e por isso não contam no tamanho do perfil.
        </CountField>
        <CountField
          id="policy-files"
          label="Arquivos por skill"
          max={200}
          value={draft.maxFiles}
          onChange={(maxFiles) => set({ maxFiles })}
        >
          Conta o SKILL.md.
        </CountField>
        <CountField
          id="policy-file-kb"
          label="Tamanho de cada arquivo, em KB"
          min={16}
          max={1024}
          value={draft.maxFileKb}
          onChange={(maxFileKb) => set({ maxFileKb })}
        >
          De 16 a 1.024.
        </CountField>
        <CountField
          id="policy-level-kb"
          label="Tamanho de cada perfil, em KB"
          min={64}
          max={4096}
          value={draft.maxLevelKb}
          onChange={(maxLevelKb) => set({ maxLevelKb })}
        >
          De 64 a 4.096. Soma as instruções e todas as skills.
        </CountField>
        <CountField
          id="policy-mcp-servers"
          label="Servidores MCP por perfil"
          max={50}
          value={draft.maxMcpServers}
          onChange={(maxMcpServers) => set({ maxMcpServers })}
        >
          As ferramentas de cada um ocupam o contexto de toda sessão.
        </CountField>
        <CountField
          id="policy-mcp-kb"
          label="Resposta de um servidor MCP, em KB"
          min={16}
          max={8192}
          value={draft.maxMcpKb}
          onChange={(maxMcpKb) => set({ maxMcpKb })}
        >
          De 16 a 8.192. Uma resposta maior é recusada, e o agente fica sabendo.
        </CountField>
        <CountField
          id="policy-mcp-seconds"
          label="Espera por um servidor MCP, em segundos"
          min={5}
          max={600}
          value={draft.mcpSeconds}
          onChange={(mcpSeconds) => set({ mcpSeconds })}
        >
          De 5 a 600.
        </CountField>
      </FieldGroup>
      <div className="flex gap-2">
        <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!changed || save.isPending}>
          {save.isPending && <Spinner data-icon="inline-start" />}
          Salvar regras
        </Button>
        {changed && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => setDraft(policy)}
          >
            Descartar mudanças
          </Button>
        )}
      </div>
    </form>
  )
}

/** O que o time restringe das regras da organização. */
export function TeamProfilePolicy({ teamId }: { teamId: string }) {
  const refresh = useRefreshProfiles()
  const organization = useQuery({ queryKey: queryKeys.profilePolicy, queryFn: () => api.getProfilePolicy() })
  const team = useQuery({
    queryKey: queryKeys.teamProfilePolicy(teamId),
    queryFn: () => api.getTeamProfilePolicy(teamId),
  })
  const save = useMutation({
    mutationFn: (to: TeamPolicy) => api.setTeamProfilePolicy(teamId, to),
    onSettled: refresh,
    onError: toastError("Não foi possível salvar as regras do time"),
  })
  const failed = organization.error ?? team.error
  const rule = (key: keyof TeamPolicy, label: string, help: string) => {
    const allowed = organization.data![key]
    return (
      <HelpSwitch
        id={`team-policy-${key}`}
        label={label}
        help={allowed ? help : "Desligado para toda a organização, e o time só pode restringir."}
        checked={allowed && team.data![key]}
        disabled={!allowed || save.isPending}
        onChange={(on) => save.mutate({ ...team.data!, [key]: on })}
      />
    )
  }
  return (
    <SettingsGroupBlock title="Regras do time">
      {failed && (
        <LoadError
          what="as regras do time"
          error={failed}
          onRetry={() => void Promise.all([organization.refetch(), team.refetch()])}
        />
      )}
      {!failed && !(organization.data && team.data) && <Skeleton className="h-20 w-full max-w-xl" />}
      {organization.data && team.data && (
        <FieldGroup>
          {rule(
            "personalSkills",
            "Skills pessoais",
            "Desligado, as sandboxes deste time não recebem as skills de cada pessoa."
          )}
          {rule(
            "commands",
            "Skills com scripts e comandos",
            "Desligado, as que rodam código não chegam às sandboxes deste time, nem as da organização."
          )}
          {rule(
            "personalPlaybooks",
            "Playbooks pessoais",
            "Desligado, no que é deste time só se usam os playbooks do time e os da organização."
          )}
          {rule(
            "personalMcp",
            "Servidores MCP pessoais",
            "Desligado, as sandboxes deste time não recebem os servidores de cada pessoa."
          )}
          {rule(
            "mcpLogins",
            "Servidores MCP com o login de cada pessoa",
            "Desligado, as sandboxes deste time não alcançam os servidores que pedem a conta de cada pessoa."
          )}
        </FieldGroup>
      )}
    </SettingsGroupBlock>
  )
}
