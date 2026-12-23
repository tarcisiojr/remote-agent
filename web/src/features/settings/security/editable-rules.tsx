import { useRef, useState } from "react"
import { useMutation, useQuery } from "@tanstack/react-query"

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { api, type BlockFrom, type Level, type Organization, type Policy, type Team, type TeamPolicy } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { BLOCK_FROM, blocksMore, FACTORY, isStricter, LEVELS } from "@/lib/security"
import { toastError } from "@/lib/toast-error"
import { SettingsGroupBlock } from "../settings-section"
import { useRefreshTeams } from "../teams/use-refresh-teams"
import { BranchesRule } from "./branches-rule"
import { ChoiceRule } from "./choice-rule"
import { RuleList } from "./rule-row"

const LEVEL_NAMES: Record<Level, string> = {
  off: "Desligado",
  tasks: "Só nas tarefas",
  all: "Em todas as sandboxes",
}
const levelName = (level: Level) => LEVEL_NAMES[level]
const allowedName = (on: boolean) => (on ? "Permitido" : "Proibido")

/** O que passa a poder acontecer ao baixar o nível de uma regra. */
const LEVEL_RISK: Record<"protectDefault" | "pushOptions", Record<"off" | "tasks", string>> = {
  protectDefault: {
    off: "Os agentes poderão publicar direto no branch padrão, sem revisão, também nas tarefas. Uma issue mal-intencionada pode levar código ao que vai para produção.",
    tasks:
      "Nas sandboxes que as pessoas abrem, os agentes poderão publicar direto no branch padrão, sem revisão. As tarefas continuam impedidas.",
  },
  pushOptions: {
    off: "Também nas tarefas, o agente poderá abrir um MR por fora da plataforma: pronto para merge e sem dizer que foi ele. Onde há branch protegido, continua recusado.",
    tasks:
      "Nas sandboxes que as pessoas abrem, o agente poderá abrir um MR por fora da plataforma: pronto para merge e sem dizer que foi ele. Onde há branch protegido, continua recusado.",
  },
}
const SANDBOX_RISK = {
  docker: "As sandboxes novas poderão rodar containers, isolados na microVM de cada uma.",
  browser: "Nos blueprints que o ligam, o agente poderá abrir páginas num navegador dentro da sandbox.",
  preview: "Quem é dono de uma sandbox poderá abrir no navegador o que o agente publicar numa porta dela.",
}

const BLOCK_NAMES: Record<BlockFrom, string> = {
  never: "Só avisar",
  critical: "Críticas",
  high: "Altas ou críticas",
  medium: "Médias ou mais graves",
}
const blockName = (from: BlockFrom) => BLOCK_NAMES[from]
const blockRisk = (to: BlockFrom) =>
  to === "never"
    ? "Versões com falhas conhecidas, até as críticas, valerão com um aviso. O que as pessoas abrirem delas roda com a conta e os segredos de cada uma."
    : `Só as falhas da faixa “${blockName(to).toLowerCase()}” impedirão uma versão. As mais leves viram aviso.`
const IMAGE_RULES = {
  unfixed: {
    label: "Contar falhas sem correção",
    help: "São as que ninguém corrigiu ainda. Uma versão impedida por elas só vale com uma exceção.",
    names: (on: boolean) => (on ? "Contam" : "Não contam"),
    risk: "As falhas que ninguém corrigiu ainda deixam de impedir e viram aviso.",
  },
  unverified: {
    label: "Imagens não verificadas",
    help: "Sem a base de falhas, ou com a de mais de 7 dias, nada é verificado. Com Impedir, nenhuma versão nova passa a valer até a base voltar.",
    names: (on: boolean) => (on ? "Impedir" : "Só avisar"),
    risk: "Imagens que não foi possível verificar valerão com um aviso, sem que se saiba que falhas têm.",
  },
}

/** Quantas sandboxes têm Docker: proibi-lo não o tira delas. */
function inUse(count: number | undefined, allowed: boolean): string | undefined {
  if (!count) return undefined
  const [has, keep] = count === 1 ? ["1 sandbox", "continua"] : [`${count} sandboxes`, "continuam"]
  return allowed ? `${has} com Docker hoje.` : `${has} de antes ${keep} com Docker.`
}

/** As regras que se mudam aqui: as da organização ou, com `team`, as do time. */
export function EditableRules({
  organization,
  team,
  base,
  policy,
  editable,
  counts,
}: {
  organization: Organization
  team?: Team
  /** O que vale na organização, que o time herda. */
  base: Policy
  policy: Policy
  editable: boolean
  /** Quem administra vê quantas sandboxes têm Docker. */
  counts: boolean
}) {
  const refresh = useRefreshTeams()
  const [risk, setRisk] = useState<{ text: string; to: Partial<TeamPolicy>; focus?: HTMLElement | null }>()
  /** Para onde vai o foco ao confirmar, quando o botão que abriu o aviso some. */
  const focusNext = useRef<HTMLElement>(null)
  const { name, policy: chosen, revision } = team ?? organization
  const save = useMutation({
    mutationFn: async (to: Partial<TeamPolicy>) => {
      const next = { name, policy: { ...chosen, ...to }, revision }
      await (team ? api.updateTeam(team.id, next) : api.setOrganization(next))
    },
    // Também na recusa: quem perdeu a vez precisa ver as regras de agora.
    onSettled: refresh,
    onError: toastError("Não foi possível salvar a regra"),
  })
  /** Salva na hora; o que afrouxa espera a pessoa ler o risco. */
  const change = (to: Partial<TeamPolicy>, text?: string, focus?: HTMLElement | null) =>
    text ? setRisk({ text, to, focus }) : save.mutate(to)
  /** Vale uma vez: cancelar o próximo aviso volta ao botão que o abriu. */
  const takeFocus = () => {
    const next = focusNext.current
    focusNext.current = null
    return next ?? true
  }
  const disabled = save.isPending
  const docker = useQuery({
    queryKey: queryKeys.dockerSandboxes(team?.id ?? ""),
    queryFn: () => api.countDockerSandboxes(team?.id),
    enabled: counts,
  })
  const { git = {}, sandbox = {}, blueprints = {} } = chosen
  const aboveIs = team ? "Da organização" : "Padrão"

  const level = (key: "protectDefault" | "pushOptions") => {
    const above = team ? base.git[key].value : FACTORY[key]
    return {
      names: levelName,
      setting: policy.git[key],
      above,
      aboveIs,
      options: editable ? LEVELS.filter((l) => !team || isStricter(l, above)) : undefined,
      chosen: git[key],
      disabled,
      onChoose: (value: Level | undefined) => {
        const next = value ?? above
        change(
          { git: { ...git, [key]: value } },
          next !== "all" && isStricter(policy.git[key].value, next) ? LEVEL_RISK[key][next] : undefined
        )
      },
    }
  }
  const allowed = (key: "docker" | "preview" | "browser") => {
    const above = team ? base.sandbox[key].value : FACTORY[key]
    return {
      names: allowedName,
      setting: policy.sandbox[key],
      above,
      aboveIs,
      // Proibido em cima, o time não tem o que escolher.
      options: editable && above ? [false] : undefined,
      chosen: sandbox[key],
      disabled,
      onChoose: (value: boolean | undefined) =>
        change({ sandbox: { ...sandbox, [key]: value } }, value === undefined ? SANDBOX_RISK[key] : undefined),
    }
  }
  const blockFrom = () => {
    const above = team ? base.blueprints.blockFrom.value : FACTORY.blockFrom
    return {
      names: blockName,
      setting: policy.blueprints.blockFrom,
      above,
      aboveIs,
      options: editable ? BLOCK_FROM.filter((b) => !team || blocksMore(b, above)) : undefined,
      chosen: blueprints.blockFrom,
      disabled,
      onChoose: (value: BlockFrom | undefined) => {
        const next = value ?? above
        change(
          { blueprints: { ...blueprints, blockFrom: value } },
          blocksMore(policy.blueprints.blockFrom.value, next) ? blockRisk(next) : undefined
        )
      },
    }
  }
  const image = (key: "unfixed" | "unverified") => {
    const { label, help, names, risk } = IMAGE_RULES[key]
    const above = team ? base.blueprints[key].value : FACTORY[key]
    return {
      label,
      help,
      names,
      setting: policy.blueprints[key],
      above,
      aboveIs,
      // Ligada em cima, o time não tem o que escolher.
      options: editable && !above ? [true] : undefined,
      chosen: blueprints[key],
      disabled,
      onChoose: (value: boolean | undefined) =>
        change(
          { blueprints: { ...blueprints, [key]: value } },
          value === undefined && policy.blueprints[key].value ? risk : undefined
        ),
    }
  }
  const dockerOn = policy.sandbox.docker.value
  const own = git.protected ?? []

  return (
    <>
      <SettingsGroupBlock title="Código">
        <RuleList>
          <ChoiceRule
            label="Proteger o branch padrão"
            help="O agente não publica direto nele: envia outro branch e abre um MR. Vale para tudo o que sai da sandbox, também o que a pessoa digita. Tarefas são as sandboxes abertas por gatilho ou agendamento."
            {...level("protectDefault")}
          />
          <BranchesRule
            setting={policy.git.protected}
            own={own}
            help={
              "Um nome ou um padrão, em que * é qualquer trecho. Valem em todas as sandboxes." +
              (team ? " Os do time se somam aos da organização." : "")
            }
            editable={editable}
            disabled={disabled}
            onAdd={(branch) =>
              save.mutateAsync({ git: { ...git, protected: [...own, branch] } }).then(
                () => true,
                () => false
              )
            }
            onRemove={(branch, field) =>
              change(
                { git: { ...git, protected: own.filter((b) => b !== branch) } },
                `Os agentes poderão publicar direto em ${branch}, sem revisão, se outra regra não o proteger.`,
                field
              )
            }
          />
          <ChoiceRule
            label="Recusar as opções do git push"
            help="Com git push -o, o GitLab abre e até aceita um MR sem passar pela plataforma. Onde há branch protegido, elas são recusadas de qualquer jeito."
            {...level("pushOptions")}
          />
        </RuleList>
      </SettingsGroupBlock>
      <SettingsGroupBlock title="Sandboxes">
        <RuleList>
          <ChoiceRule
            label="Docker"
            help="Criar sandboxes de blueprints com Docker. As que já existem continuam com o delas."
            {...allowed("docker")}
            note={docker.isError ? "Não foi possível contar as sandboxes com Docker." : inUse(docker.data, dockerOn)}
          />
          <ChoiceRule
            label="Preview"
            help="O dono abre no navegador as portas da sandbox. Proibido, as abas abertas param em até 30 segundos."
            {...allowed("preview")}
          />
          <ChoiceRule
            label="Navegador do agente"
            help="Nos blueprints que o ligam, o agente abre páginas num navegador sem tela e tira prints para o dono. Ele só alcança a sandbox e os destinos liberados na rede. Proibido, para também nas sandboxes abertas."
            {...allowed("browser")}
          />
        </RuleList>
      </SettingsGroupBlock>
      <SettingsGroupBlock title="Imagens dos blueprints">
        <RuleList>
          <ChoiceRule
            label="Impedir versões com falhas"
            help="Vale para falhas com correção que a versão acrescentou. As da imagem da plataforma só avisam. A versão impedida não passa a valer, e a anterior continua. Uma falha publicada depois impede só uma semana mais tarde."
            {...blockFrom()}
          />
          <ChoiceRule {...image("unfixed")} />
          <ChoiceRule {...image("unverified")} />
        </RuleList>
      </SettingsGroupBlock>
      <AlertDialog open={!!risk} onOpenChange={(open) => !open && setRisk(undefined)}>
        <AlertDialogContent finalFocus={takeFocus}>
          <AlertDialogHeader>
            <AlertDialogTitle>Deixar esta regra mais aberta?</AlertDialogTitle>
            <AlertDialogDescription>{risk?.text} A mudança fica na auditoria.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancelar</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (risk) save.mutate(risk.to)
                focusNext.current = risk?.focus ?? null
                setRisk(undefined)
              }}
            >
              Deixar mais aberta
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
