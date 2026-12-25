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
import {
  api,
  type BlockFrom,
  type Level,
  type Organization,
  type Policy,
  type SecondFactorRule,
  type Setting,
  type Team,
  type TeamPolicy,
} from "@/lib/api"
import { DAY, formatDuration, HOUR, MINUTE } from "@/lib/duration"
import { formatMemory } from "@/lib/lifecycle"
import {
  BLOCK_NAMES,
  describeRule,
  dockerInUse,
  idleLimit,
  LEVEL_NAMES,
  openingOf,
  SECOND_FACTOR_NAMES,
  WEB_EDITOR_MISSING,
  webEditorsNote,
} from "@/lib/policy-rules"
import { queryKeys } from "@/lib/query-keys"
import { RECORDING_FACTORY } from "@/lib/recordings"
import {
  BLOCK_FROM,
  blocksMore,
  FACTORY,
  FIX_FACTORY,
  SPLIT_FACTORY,
  isStricter,
  LEVELS,
  LOGIN_FACTORY,
  longer,
  SECOND_FACTOR_RULES,
} from "@/lib/security"
import { toastError } from "@/lib/toast-error"
import { SettingsGroupBlock } from "../settings-section"
import { useRefreshTeams } from "../teams/use-refresh-teams"
import { BranchesRule } from "./branches-rule"
import { ChoiceRule } from "./choice-rule"
import { RuleList } from "./rule-row"

const levelName = (level: Level) => LEVEL_NAMES[level]
const allowedName = (on: boolean) => (on ? "Permitido" : "Proibido")

const blockName = (from: BlockFrom) => BLOCK_NAMES[from]
const IMAGE_RULES = {
  unfixed: {
    label: "Contar falhas sem correção",
    help: "São as que ninguém corrigiu ainda. Uma versão impedida por elas só vale com uma exceção.",
    names: (on: boolean) => (on ? "Contam" : "Não contam"),
  },
  unverified: {
    label: "Imagens não verificadas",
    help: "Sem a base de falhas, ou com a de mais de 7 dias, nada é verificado. Com Impedir, o que está sem verificação em dia não abre sandboxes novas até a base voltar.",
    names: (on: boolean) => (on ? "Impedir" : "Só avisar"),
  },
}

const REVIEW_SWITCHES = {
  enabled: {
    label: "Revisor de código",
    help: "Um gatilho pode pôr um agente para comentar os MRs e PRs. Ele lê numa sandbox que não publica código.",
  },
  forkLogin: {
    label: "Login do agente em forks",
    help: "Sem ele, um agente que precisa de login ou de chave não revisa um fork. A revisão de um fork só começa a pedido de quem administra o repositório.",
  },
}
interface LimitText {
  label: string
  help: string
  steps: number[]
  names: (n: number) => string
}
interface SwitchText {
  label: string
  help: string
}
/** Uma regra de um grupo: o que vem de cima, o que vale, o escolhido aqui e como mudá-lo. */
interface OneRule<T> {
  /** O nome na API, que traz o risco de abri-la. */
  rule: string
  above: T
  setting: Setting<T>
  own?: T
  to: (value: T | undefined) => Partial<TeamPolicy>
}
const REVIEW_LIMITS: Record<"maxDiffKB" | "maxMinutes" | "maxComments", LimitText> = {
  maxDiffKB: {
    label: "Maior mudança revisada",
    help: "É o tamanho do diff. Acima dele, o agente não lê, e a plataforma avisa no MR ou PR.",
    steps: [64, 128, 256, 512, 1024, 2048],
    names: (n: number) => (n >= 1024 ? `${n / 1024} MB` : `${n} KB`),
  },
  maxMinutes: {
    label: "Tempo de cada revisão",
    help: "Passado ele, a sandbox é apagada, e a plataforma avisa no MR ou PR.",
    steps: [5, 10, 20, 40, 60, 120],
    names: (n: number) => (n === 1 ? "1 minuto" : `${n} minutos`),
  },
  maxComments: {
    label: "Comentários por revisão",
    help: "O agente escolhe os mais graves.",
    steps: [5, 10, 20, 50, 100],
    names: (n: number) => (n === 1 ? "1 comentário" : `${n} comentários`),
  },
}

const PUBLISH_PRINTS = {
  label: "Prints publicados pelo agente",
  help: "Nos gatilhos que o ligam, o agente publica no MR da tarefa os prints que tirou, sem ninguém olhar antes. Uma imagem pode mostrar senha, token ou dado de alguém. Quem é dono da sandbox publica de qualquer jeito.",
}

const CONFIRM_LOGIN = {
  label: "Conta do login dos agentes",
  help: "O login de um agente vale em todas as sandboxes da pessoa, e um agente enganado pode trocá-lo pelo de outra conta. Perguntar: se a conta mudou, nenhuma sandbox dela liga até ela dizer se foi ela.",
  names: (on: boolean) => (on ? "Perguntar" : "Não conferir"),
}

const EDITOR = {
  label: "Editor na máquina da pessoa",
  help: "O dono abre a sandbox no editor que já usa, por SSH, com os arquivos e um terminal dela. Permitido, os arquivos podem ser copiados para a máquina dele. A rede da sandbox continua a mesma.",
}
const EDITOR_TIME = {
  label: "Duração do acesso pelo editor",
  help: "Passado o prazo, a conexão cai, e a pessoa pede outro código. Sair da plataforma também a encerra.",
  steps: [15 * MINUTE, HOUR, 4 * HOUR, 8 * HOUR, 12 * HOUR],
  names: formatDuration,
}

const WEB_EDITOR = {
  label: "Editor no navegador",
  help: "O dono edita o código da sandbox em outra aba e envia os commits, sem terminal. Cada editor é um ambiente à parte, com memória própria e sem os segredos dela. Proibido, os abertos são encerrados na hora.",
}
const WEB_EDITOR_TIME = {
  label: "Duração do editor no navegador",
  help: "Passado o prazo, ele se encerra, e a pessoa abre outro. Sem uso, ele se encerra antes.",
  steps: EDITOR_TIME.steps,
  names: formatDuration,
}
const WEB_EDITOR_MEMORY = {
  label: "Memória do editor no navegador",
  help: "É o que cada editor reserva, fora a memória da sandbox, e conta no uso e no orçamento. Projetos grandes, sobretudo em Java, precisam de mais.",
  steps: [1024, 2048, 3072, 4096, 8192],
  names: formatMemory,
}

const FIX_SWITCHES = {
  enabled: {
    label: "Correção do CI",
    help: "Um gatilho pode devolver ao agente a falha do CI do MR ou PR que ele abriu, com o fim do log. Cada gatilho ainda precisa ser ligado.",
  },
  pipelineFiles: {
    label: "Mudar o pipeline ao corrigir",
    help: "Proibido, a plataforma para e avisa uma pessoa se a definição do pipeline mudar depois de o agente receber uma falha.",
  },
}
const FIX_LIMITS: Record<"maxAttempts" | "logKB", LimitText> = {
  maxAttempts: {
    label: "Tentativas por MR ou PR",
    help: "É o teto, seja o que for que o gatilho peça. Gastas todas, o agente para, e uma pessoa é avisada.",
    steps: [1, 2, 3, 4, 5],
    names: (n: number) => (n === 1 ? "1 tentativa" : `${n} tentativas`),
  },
  logKB: {
    label: "Trecho do log do CI",
    help: "É quanto do fim dos logs o agente recebe, somando os jobs. O que parece credencial sai antes.",
    steps: [8, 16, 32, 64, 128],
    names: (n: number) => `${n} KB`,
  },
}

const RECORDING_SWITCH = {
  label: "Gravar sessões",
  help: "Cada pessoa escolhe, em cada sessão, se grava a tela dela, e só ela vê a gravação. Quem acompanha é avisado, e quem administra só sabe que ela existe. Os valores das variáveis são apagados; uma senha que a plataforma não conhece, não.",
}
const RECORDING_LIMITS: Record<"keepDays" | "sessionMB" | "personMB", LimitText> = {
  keepDays: {
    label: "Prazo das gravações",
    help: "Conta do começo da gravação. Um prazo menor vale também para as que já existem e apaga as que passaram dele.",
    steps: [1, 7, 14, 30, 60, 90, 180, 365],
    names: (n: number) => formatDuration(n * DAY),
  },
  sessionMB: {
    label: "Tamanho de cada gravação",
    help: "Ao chegar nele, a gravação para, a pessoa é avisada, e o que já foi gravado fica.",
    steps: [5, 10, 20, 50, 100],
    names: (n: number) => `${n} MB`,
  },
  personMB: {
    label: "Espaço de cada pessoa",
    help: "É a soma das gravações dela. Cheio, ela não grava até apagar alguma.",
    steps: [50, 100, 200, 500, 1000, 2000],
    names: (n: number) => `${n} MB`,
  },
}
const SPLIT_ENABLED = {
  label: "Tarefas divididas",
  help: "Uma pessoa divide uma tarefa entre vários agentes, cada um na sua sandbox, ou confirma a divisão que um agente propôs. Cada parte conta nos limites e no orçamento.",
}
const SPLIT_LIMITS: Record<"maxParts" | "parallel", LimitText> = {
  maxParts: {
    label: "Partes por tarefa",
    help: "Não conta a etapa final, que junta as partes.",
    steps: [2, 3, 4, 6, 8, 12],
    names: (n: number) => `${n} partes`,
  },
  parallel: {
    label: "Partes ao mesmo tempo",
    help: "As outras esperam a vez. Uma tarefa nunca ocupa a última vaga de quem a criou.",
    steps: [1, 2, 3, 4, 6, 8, 12],
    names: (n: number) => (n === 1 ? "1 parte" : `${n} partes`),
  },
}

const LOGIN_MAX = [HOUR, 4 * HOUR, 8 * HOUR, 12 * HOUR, DAY, 7 * DAY, 30 * DAY]
const LOGIN_IDLE = [15 * MINUTE, 30 * MINUTE, HOUR, 2 * HOUR, 4 * HOUR, 8 * HOUR, 0]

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
  /** A mudança que encerra os editores no navegador, até a pessoa ver quantos são. */
  const [ending, setEnding] = useState<Partial<TeamPolicy>>()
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
  const webEditors = useQuery({
    queryKey: queryKeys.webEditors(team?.id ?? ""),
    queryFn: () => api.countWebEditors(team?.id),
    enabled: counts,
  })
  const {
    git = {},
    sandbox = {},
    blueprints = {},
    review = {},
    fix = {},
    recording = {},
    split = {},
    login = {},
  } = chosen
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
          isStricter(policy.git[key].value, next) ? openingOf(`git.${key}`, next, policy.git[key].value) : undefined
        )
      },
    }
  }
  const allowed = (key: "docker" | "preview" | "browser" | "teamVariables" | "taskVariables") => {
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
        change(
          { sandbox: { ...sandbox, [key]: value } },
          value === undefined ? openingOf(`sandbox.${key}`, true, false) : undefined
        ),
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
          blocksMore(policy.blueprints.blockFrom.value, next)
            ? openingOf("blueprints.blockFrom", next, policy.blueprints.blockFrom.value)
            : undefined
        )
      },
    }
  }
  const image = (key: "unfixed" | "unverified") => {
    const { label, help, names } = IMAGE_RULES[key]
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
          value === undefined && policy.blueprints[key].value ? openingOf(`blueprints.${key}`, false, true) : undefined
        ),
    }
  }
  /** Uma regra que o time só proíbe. O que a organização proibiu, ele não escolhe. */
  const switchRule = ({ label, help }: SwitchText, { rule, above, setting, own, to }: OneRule<boolean>) => ({
    label,
    help,
    names: allowedName,
    setting,
    above,
    aboveIs,
    options: editable && (!team || above) ? [!above] : undefined,
    chosen: own,
    disabled,
    onChoose: (value: boolean | undefined) =>
      change(to(value), (value ?? above) && !setting.value ? openingOf(rule, true, false) : undefined),
  })
  /** Um limite que o time só diminui. */
  const limitRule = ({ label, help, names, steps }: LimitText, { rule, above, setting, own, to }: OneRule<number>) => {
    // Pela API, o valor pode ser outro que não os da lista.
    const all = own === undefined ? steps : [...new Set([...steps, own])].sort((a, b) => a - b)
    return {
      label,
      help,
      names,
      setting,
      above,
      aboveIs,
      options: editable ? all.filter((n) => !team || n < above) : undefined,
      chosen: own,
      disabled,
      onChoose: (value: number | undefined) =>
        change(
          to(value),
          (value ?? above) > setting.value ? openingOf(rule, value ?? above, setting.value) : undefined
        ),
    }
  }
  const reviewSwitch = (key: keyof typeof REVIEW_SWITCHES) =>
    switchRule(REVIEW_SWITCHES[key], {
      rule: `review.${key}`,
      above: team ? base.review[key].value : FACTORY[key],
      setting: policy.review[key],
      own: review[key],
      to: (value) => ({ review: { ...review, [key]: value } }),
    })
  const reviewLimit = (key: keyof typeof REVIEW_LIMITS) =>
    limitRule(REVIEW_LIMITS[key], {
      rule: `review.${key}`,
      above: team ? base.review[key].value : FACTORY[key],
      setting: policy.review[key],
      own: review[key],
      to: (value) => ({ review: { ...review, [key]: value } }),
    })
  const fixSwitch = (key: keyof typeof FIX_SWITCHES) =>
    switchRule(FIX_SWITCHES[key], {
      rule: `fix.${key}`,
      above: team ? base.fix[key].value : FIX_FACTORY[key],
      setting: policy.fix[key],
      own: fix[key],
      to: (value) => ({ fix: { ...fix, [key]: value } }),
    })
  const fixLimit = (key: keyof typeof FIX_LIMITS) =>
    limitRule(FIX_LIMITS[key], {
      rule: `fix.${key}`,
      above: team ? base.fix[key].value : FIX_FACTORY[key],
      setting: policy.fix[key],
      own: fix[key],
      to: (value) => ({ fix: { ...fix, [key]: value } }),
    })
  const recordingLimit = (key: keyof typeof RECORDING_LIMITS) =>
    limitRule(RECORDING_LIMITS[key], {
      rule: `recording.${key}`,
      above: team ? base.recording[key].value : RECORDING_FACTORY[key],
      setting: policy.recording[key],
      own: recording[key],
      to: (value) => ({ recording: { ...recording, [key]: value } }),
    })
  const recordingSwitch = switchRule(RECORDING_SWITCH, {
    rule: "recording.enabled",
    above: team ? base.recording.enabled.value : RECORDING_FACTORY.enabled,
    setting: policy.recording.enabled,
    own: recording.enabled,
    to: (value) => ({ recording: { ...recording, enabled: value } }),
  })
  const splitLimit = (key: keyof typeof SPLIT_LIMITS) =>
    limitRule(SPLIT_LIMITS[key], {
      rule: `split.${key}`,
      above: team ? base.split[key].value : SPLIT_FACTORY[key],
      setting: policy.split[key],
      own: split[key],
      to: (value) => ({ split: { ...split, [key]: value } }),
    })
  const loginRule = (key: "maxSeconds" | "idleSeconds", names: (seconds: number) => string, steps: number[]) => {
    const { value } = policy.login[key]
    return {
      names,
      setting: policy.login[key],
      above: LOGIN_FACTORY[key],
      aboveIs,
      // Pela API, o valor pode ser outro que não os da lista.
      options: editable ? [...new Set([...steps, value])].sort((a, b) => (longer(a, b) ? 1 : -1)) : undefined,
      chosen: login[key],
      disabled,
      onChoose: (to: number | undefined) =>
        change(
          { login: { ...login, [key]: to } },
          longer(to ?? LOGIN_FACTORY[key], value) ? openingOf(`login.${key}`, to, value) : undefined
        ),
    }
  }
  const secondFactor = () => {
    const { value } = policy.login.secondFactor
    return {
      names: (rule: SecondFactorRule) => SECOND_FACTOR_NAMES[rule],
      setting: policy.login.secondFactor,
      above: LOGIN_FACTORY.secondFactor,
      aboveIs,
      options: editable ? SECOND_FACTOR_RULES : undefined,
      chosen: login.secondFactor,
      disabled,
      onChoose: (to: SecondFactorRule | undefined) => {
        const next = to ?? LOGIN_FACTORY.secondFactor
        const looser = SECOND_FACTOR_RULES.indexOf(next) < SECOND_FACTOR_RULES.indexOf(value)
        change(
          { login: { ...login, secondFactor: to } },
          looser ? openingOf("login.secondFactor", next, value) : undefined
        )
      },
    }
  }
  const tokens = useQuery({
    queryKey: queryKeys.apiTokenPolicy,
    queryFn: () => api.getApiTokenPolicy(),
    enabled: !team,
  })
  const { enabled: tokensOn, loginDays = 0 } = tokens.data ?? {}
  const chat = useQuery({ queryKey: queryKeys.chatAccounts, queryFn: () => api.listChatAccounts(), enabled: !team })
  const chatOn = !!chat.data?.items.length
  const accessStops = (tokensOn || chatOn) && loginDays > 0 && policy.login.maxSeconds.value >= loginDays * DAY
  const publishPrints = switchRule(PUBLISH_PRINTS, {
    rule: "sandbox.publishPrints",
    above: team ? base.sandbox.publishPrints.value : FACTORY.publishPrints,
    setting: policy.sandbox.publishPrints,
    own: sandbox.publishPrints,
    to: (value) => ({ sandbox: { ...sandbox, publishPrints: value } }),
  })
  // Esta protege: o time só a liga, e desligar é que abre.
  const confirmsAbove = team ? base.sandbox.confirmLogin.value : FACTORY.confirmLogin
  const confirmLogin = {
    ...CONFIRM_LOGIN,
    setting: policy.sandbox.confirmLogin,
    above: confirmsAbove,
    aboveIs,
    options: editable && (!team || !confirmsAbove) ? [!confirmsAbove] : undefined,
    chosen: sandbox.confirmLogin,
    disabled,
    onChoose: (value: boolean | undefined) =>
      change(
        { sandbox: { ...sandbox, confirmLogin: value } },
        policy.sandbox.confirmLogin.value && !(value ?? confirmsAbove)
          ? openingOf("sandbox.confirmLogin", false, true)
          : undefined
      ),
  }
  const editor = switchRule(EDITOR, {
    rule: "sandbox.editor",
    above: team ? base.sandbox.editor.value : FACTORY.editor,
    setting: policy.sandbox.editor,
    own: sandbox.editor,
    to: (value) => ({ sandbox: { ...sandbox, editor: value } }),
  })
  const editorTime = limitRule(EDITOR_TIME, {
    rule: "sandbox.editorSeconds",
    above: team ? base.sandbox.editorSeconds.value : FACTORY.editorSeconds,
    setting: policy.sandbox.editorSeconds,
    own: sandbox.editorSeconds,
    to: (value) => ({ sandbox: { ...sandbox, editorSeconds: value } }),
  })
  const webEditorOn = policy.sandbox.webEditor.value
  const webEditor = switchRule(WEB_EDITOR, {
    rule: "sandbox.webEditor",
    above: team ? base.sandbox.webEditor.value : FACTORY.webEditor,
    setting: policy.sandbox.webEditor,
    own: sandbox.webEditor,
    to: (value) => ({ sandbox: { ...sandbox, webEditor: value } }),
  })
  const chooseWebEditor = (value: boolean | undefined) => {
    if (!webEditorOn || (value ?? webEditor.above)) return webEditor.onChoose(value)
    // Fechar encerra o que as pessoas têm aberto: quem fecha vê quantos são, contados agora.
    void webEditors.refetch()
    setEnding({ sandbox: { ...sandbox, webEditor: value } })
  }
  const webEditorTime = limitRule(WEB_EDITOR_TIME, {
    rule: "sandbox.webEditorSeconds",
    above: team ? base.sandbox.webEditorSeconds.value : FACTORY.webEditorSeconds,
    setting: policy.sandbox.webEditorSeconds,
    own: sandbox.webEditorSeconds,
    to: (value) => ({ sandbox: { ...sandbox, webEditorSeconds: value } }),
  })
  const webEditorMemory = limitRule(WEB_EDITOR_MEMORY, {
    rule: "sandbox.webEditorMemoryMb",
    above: team ? base.sandbox.webEditorMemoryMb.value : FACTORY.webEditorMemoryMb,
    setting: policy.sandbox.webEditorMemoryMb,
    own: sandbox.webEditorMemoryMb,
    to: (value) => ({ sandbox: { ...sandbox, webEditorMemoryMb: value } }),
  })
  const missing = webEditors.data?.missing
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
                openingOf("git.protected", [], [branch]),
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
            note={
              docker.isError ? "Não foi possível contar as sandboxes com Docker." : dockerInUse(docker.data, dockerOn)
            }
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
          <ChoiceRule {...confirmLogin} />
          <ChoiceRule {...publishPrints} />
          <ChoiceRule {...editor} />
          <ChoiceRule {...editorTime} />
          <ChoiceRule
            {...webEditor}
            onChoose={chooseWebEditor}
            note={
              missing ? WEB_EDITOR_MISSING[missing] : webEditorOn && counts ? webEditorsNote(webEditors) : undefined
            }
          />
          <ChoiceRule {...webEditorTime} />
          <ChoiceRule {...webEditorMemory} />
          <ChoiceRule
            label="Variáveis de time"
            help="As sandboxes de um time recebem as variáveis que os maintainers guardam nele. Proibido, as sessões novas abrem sem elas; as já abertas continuam com os valores até terminar."
            {...allowed("teamVariables")}
          />
          <ChoiceRule
            label="Variáveis da pessoa nas tarefas"
            help="O dono de um gatilho ou agendamento escolhe quais das variáveis dele as tarefas recebem; um novo começa com nenhuma. Proibido, nenhuma vai, nem as já escolhidas."
            {...allowed("taskVariables")}
          />
        </RuleList>
      </SettingsGroupBlock>
      <SettingsGroupBlock title="Revisão de código">
        <RuleList>
          <ChoiceRule {...reviewSwitch("enabled")} />
          <ChoiceRule {...reviewSwitch("forkLogin")} />
          <ChoiceRule {...reviewLimit("maxDiffKB")} />
          <ChoiceRule {...reviewLimit("maxMinutes")} />
          <ChoiceRule {...reviewLimit("maxComments")} />
        </RuleList>
      </SettingsGroupBlock>
      <SettingsGroupBlock title="Correção do CI">
        <RuleList>
          <ChoiceRule {...fixSwitch("enabled")} />
          <ChoiceRule {...fixSwitch("pipelineFiles")} />
          <ChoiceRule {...fixLimit("maxAttempts")} />
          <ChoiceRule {...fixLimit("logKB")} />
        </RuleList>
      </SettingsGroupBlock>
      <SettingsGroupBlock title="Gravação de sessões">
        <RuleList>
          <ChoiceRule {...recordingSwitch} />
          <ChoiceRule {...recordingLimit("keepDays")} />
          <ChoiceRule {...recordingLimit("sessionMB")} />
          <ChoiceRule {...recordingLimit("personMB")} />
        </RuleList>
      </SettingsGroupBlock>
      <SettingsGroupBlock title="Tarefas divididas">
        <RuleList>
          <ChoiceRule
            {...switchRule(SPLIT_ENABLED, {
              rule: "split.enabled",
              above: team ? base.split.enabled.value : SPLIT_FACTORY.enabled,
              setting: policy.split.enabled,
              own: split.enabled,
              to: (value) => ({ split: { ...split, enabled: value } }),
            })}
          />
          <ChoiceRule {...splitLimit("maxParts")} />
          <ChoiceRule {...splitLimit("parallel")} />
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
      {!team && (
        <SettingsGroupBlock title="Login no navegador">
          <RuleList>
            <ChoiceRule
              label="Validade do login"
              help="Passado esse tempo desde que entrou, a pessoa entra de novo, mesmo que esteja usando. Ela é avisada antes, e o que roda nas sandboxes continua."
              {...loginRule("maxSeconds", formatDuration, LOGIN_MAX)}
              note={
                accessStops
                  ? `${!chatOn ? "Os tokens de API" : tokensOn ? "Os tokens de API e a conversa pelo chat" : "A conversa pelo chat"} de quem usa um provedor ${tokensOn ? "param" : "para"} ${formatDuration(loginDays * DAY)} depois da última entrada, mesmo com a pessoa conectada. O prazo fica em Acesso.`
                  : undefined
              }
            />
            <ChoiceRule
              label="Tempo sem uso"
              help="Conta o que a pessoa digita, clica ou rola nesta interface. Uma tela aberta que só recebe texto não conta, nem o uso de um preview."
              {...loginRule("idleSeconds", idleLimit, LOGIN_IDLE)}
            />
            <ChoiceRule
              label="Segundo fator de quem entra com senha"
              help="De quem ainda não tem, o login cai na hora, os tokens de API param, e o próximo login leva a ligar. Ligue o seu antes. O de quem entra por um provedor se exige no provedor, em Acesso."
              {...secondFactor()}
            />
          </RuleList>
        </SettingsGroupBlock>
      )}
      <AlertDialog open={!!ending} onOpenChange={(open) => !open && setEnding(undefined)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Proibir o editor no navegador?</AlertDialogTitle>
            <AlertDialogDescription>
              {webEditors.isFetching ? "Contando os editores abertos…" : webEditorsNote(webEditors)}{" "}
              {describeRule("sandbox.webEditor").closing} A mudança fica na auditoria.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancelar</AlertDialogCancel>
            <AlertDialogAction
              disabled={webEditors.isFetching}
              onClick={() => {
                if (ending) save.mutate(ending, { onSettled: () => void webEditors.refetch() })
                setEnding(undefined)
              }}
            >
              Proibir e encerrar
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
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
