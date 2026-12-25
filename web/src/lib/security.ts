import type {
  BlockFrom,
  Level,
  LoginRules,
  Policy,
  PolicyOrigin,
  SecondFactorRule,
  Setting,
  TeamPolicy,
} from "./api/types"
import { effectiveAuthorship } from "./authorship"
import { effectiveSharing, withPreview } from "./sharing"
import { DAY, formatDuration, HOUR } from "./duration"
import { effectiveRecording, RECORDING_FACTORY } from "./recordings"

/** Do mais aberto ao mais fechado. */
export const LEVELS: readonly Level[] = ["off", "tasks", "all"]
const rank = (level: Level) => LEVELS.indexOf(level)
export const isStricter = (a: Level, b: Level) => rank(a) > rank(b)

/** Da que mais deixa passar à que menos deixa. */
export const BLOCK_FROM: readonly BlockFrom[] = ["never", "critical", "high", "medium"]
export const blocksMore = (a: BlockFrom, b: BlockFrom) => BLOCK_FROM.indexOf(a) > BLOCK_FROM.indexOf(b)

/** O que vale numa instalação nova, antes de alguém escolher. */
export const FACTORY = {
  protectDefault: "all",
  pushOptions: "tasks",
  docker: true,
  preview: true,
  browser: true,
  teamVariables: true,
  taskVariables: true,
  publishPrints: false,
  editor: false,
  editorSeconds: 8 * HOUR,
  webEditor: false,
  webEditorSeconds: 8 * HOUR,
  webEditorMemoryMb: 2048,
  confirmLogin: true,
  blockFrom: "critical",
  unfixed: false,
  unverified: false,
  enabled: true,
  forkLogin: false,
  maxDiffKB: 256,
  maxMinutes: 20,
  maxComments: 20,
} as const satisfies Record<string, Level | BlockFrom | boolean | number>

/** O mesmo, da correção do CI. */
export const FIX_FACTORY = { enabled: true, pipelineFiles: false, maxAttempts: 5, logKB: 32 } as const satisfies Record<
  string,
  boolean | number
>

/** O mesmo, das tarefas divididas. */
export const SPLIT_FACTORY = { enabled: true, maxParts: 4, parallel: 2 } as const satisfies Record<
  string,
  boolean | number
>

/** O mesmo, do login no navegador. */
export const LOGIN_FACTORY = { maxSeconds: 12 * HOUR, idleSeconds: 0, secondFactor: "optional" } as const satisfies {
  [K in keyof LoginRules]-?: LoginRules[K]
}
/** Da mais aberta à mais fechada. */
export const SECOND_FACTOR_RULES: readonly SecondFactorRule[] = ["optional", "admins", "everyone"]
/** Zero é sem limite, e portanto o maior. */
export const longer = (a: number, b: number) => (a || Infinity) > (b || Infinity)

export type Rules = Omit<
  Policy,
  | "idleSuspend"
  | "doneSuspend"
  | "doneKeep"
  | "keepSuspended"
  | "keepOnMax"
  | "agentTokenTTL"
  | "printKeep"
  | "sandboxesPerUser"
  | "runningPerUser"
  | "pinnedPerUser"
  | "sizes"
>

const byTeam = <T>(value: T): Setting<T> => ({ value, origin: "team" })

/** Junta a organização e o time como o control plane, para a demonstração e os testes. */
export function effectiveRules(org: Partial<TeamPolicy> = {}, team: Partial<TeamPolicy> = {}): Rules {
  const chosen = <T>(factory: T, value?: T): Setting<T> =>
    value === undefined ? { value: factory, origin: "installation" } : { value, origin: "organization" }
  /** Numa opção sem "ausente", o valor igual ao padrão é o padrão. */
  const flag = (value: boolean, factory: boolean) => chosen(factory, value === factory ? undefined : value)
  const onlyOff = (from: Setting<boolean>, off?: boolean) => (from.value && off ? byTeam(false) : from)
  const stricter = (from: Setting<Level>, level?: Level) =>
    level && isStricter(level, from.value) ? byTeam(level) : from
  const onlyOn = (from: Setting<boolean>, on?: boolean) => (!from.value && on ? byTeam(true) : from)
  const atMost = (from: Setting<number>, value?: number) =>
    value !== undefined && value < from.value ? byTeam(value) : from
  const { review: orgReview = {} } = org
  const { review: teamReview = {} } = team
  const reviewLimit = (key: "maxDiffKB" | "maxMinutes" | "maxComments") =>
    atMost(chosen<number>(FACTORY[key], orgReview[key]), teamReview[key])
  const { fix: orgFix = {} } = org
  const { fix: teamFix = {} } = team
  const fixSwitch = (key: "enabled" | "pipelineFiles") =>
    onlyOff(chosen<boolean>(FIX_FACTORY[key], orgFix[key]), teamFix[key] === false)
  const fixLimit = (key: "maxAttempts" | "logKB") => atMost(chosen<number>(FIX_FACTORY[key], orgFix[key]), teamFix[key])
  const { split: orgSplit = {} } = org
  const { split: teamSplit = {} } = team
  const splitLimit = (key: "maxParts" | "parallel") =>
    atMost(chosen<number>(SPLIT_FACTORY[key], orgSplit[key]), teamSplit[key])
  const blockFrom = chosen<BlockFrom>(FACTORY.blockFrom, org.blueprints?.blockFrom)
  const teamBlocks = team.blueprints?.blockFrom
  const extra = (team.git?.protected ?? []).filter((b) => !org.git?.protected?.includes(b))
  const listed = org.git?.protected ?? []
  const origin: PolicyOrigin = extra.length > 0 ? "team" : listed.length > 0 ? "organization" : "installation"
  const preview = onlyOff(chosen<boolean>(FACTORY.preview, org.sandbox?.preview), team.sandbox?.preview === false)
  const enabled = onlyOff(flag(!!org.teamAccounts, false), team.noTeamAccounts)
  return {
    maintainersEdit: onlyOff(flag(!!org.maintainersEdit, false), team.maintainersEdit === false),
    webhooks: onlyOff(flag(!org.noWebhooks, true), team.noWebhooks),
    authorship: effectiveAuthorship(org.authorship, team.authorship),
    git: {
      protectDefault: stricter(
        chosen<Level>(FACTORY.protectDefault, org.git?.protectDefault),
        team.git?.protectDefault
      ),
      protected: { value: [...listed, ...extra], origin },
      pushOptions: stricter(chosen<Level>(FACTORY.pushOptions, org.git?.pushOptions), team.git?.pushOptions),
    },
    sandbox: {
      docker: onlyOff(chosen<boolean>(FACTORY.docker, org.sandbox?.docker), team.sandbox?.docker === false),
      preview,
      browser: onlyOff(chosen<boolean>(FACTORY.browser, org.sandbox?.browser), team.sandbox?.browser === false),
      teamVariables: onlyOff(
        chosen<boolean>(FACTORY.teamVariables, org.sandbox?.teamVariables),
        team.sandbox?.teamVariables === false
      ),
      taskVariables: onlyOff(
        chosen<boolean>(FACTORY.taskVariables, org.sandbox?.taskVariables),
        team.sandbox?.taskVariables === false
      ),
      publishPrints: onlyOff(
        chosen<boolean>(FACTORY.publishPrints, org.sandbox?.publishPrints),
        team.sandbox?.publishPrints === false
      ),
      editor: onlyOff(chosen<boolean>(FACTORY.editor, org.sandbox?.editor), team.sandbox?.editor === false),
      editorSeconds: atMost(
        chosen<number>(FACTORY.editorSeconds, org.sandbox?.editorSeconds),
        team.sandbox?.editorSeconds
      ),
      webEditor: onlyOff(chosen<boolean>(FACTORY.webEditor, org.sandbox?.webEditor), team.sandbox?.webEditor === false),
      webEditorSeconds: atMost(
        chosen<number>(FACTORY.webEditorSeconds, org.sandbox?.webEditorSeconds),
        team.sandbox?.webEditorSeconds
      ),
      webEditorMemoryMb: atMost(
        chosen<number>(FACTORY.webEditorMemoryMb, org.sandbox?.webEditorMemoryMb),
        team.sandbox?.webEditorMemoryMb
      ),
      confirmLogin: onlyOn(
        chosen<boolean>(FACTORY.confirmLogin, org.sandbox?.confirmLogin),
        team.sandbox?.confirmLogin
      ),
    },
    teamAccounts: { enabled, anyRepo: enabled.value ? flag(!!org.teamAccountsAnyRepo, false) : enabled },
    personalTokens: flag(!org.personalTokensOff, true),
    boardMovers: onlyOff(flag(!!org.boardMovers, false), team.noBoardMovers),
    sharing: withPreview(effectiveSharing(org.sharing, team.sharing), preview),
    blueprints: {
      blockFrom: teamBlocks && blocksMore(teamBlocks, blockFrom.value) ? byTeam(teamBlocks) : blockFrom,
      unfixed: onlyOn(chosen<boolean>(FACTORY.unfixed, org.blueprints?.unfixed), team.blueprints?.unfixed),
      unverified: onlyOn(chosen<boolean>(FACTORY.unverified, org.blueprints?.unverified), team.blueprints?.unverified),
    },
    review: {
      enabled: onlyOff(chosen<boolean>(FACTORY.enabled, orgReview.enabled), teamReview.enabled === false),
      forkLogin: onlyOff(chosen<boolean>(FACTORY.forkLogin, orgReview.forkLogin), teamReview.forkLogin === false),
      maxDiffKB: reviewLimit("maxDiffKB"),
      maxMinutes: reviewLimit("maxMinutes"),
      maxComments: reviewLimit("maxComments"),
    },
    fix: {
      enabled: fixSwitch("enabled"),
      pipelineFiles: fixSwitch("pipelineFiles"),
      maxAttempts: fixLimit("maxAttempts"),
      logKB: fixLimit("logKB"),
    },
    recording: effectiveRecording(org.recording, team.recording),
    split: {
      enabled: onlyOff(chosen<boolean>(SPLIT_FACTORY.enabled, orgSplit.enabled), teamSplit.enabled === false),
      maxParts: splitLimit("maxParts"),
      parallel: splitLimit("parallel"),
    },
    login: {
      maxSeconds: chosen<number>(LOGIN_FACTORY.maxSeconds, org.login?.maxSeconds),
      idleSeconds: chosen<number>(LOGIN_FACTORY.idleSeconds, org.login?.idleSeconds),
      secondFactor: chosen<SecondFactorRule>(LOGIN_FACTORY.secondFactor, org.login?.secondFactor),
    },
  }
}

/** O que está mais aberto do que numa instalação nova. */
export function looserThanFactory(rules: Rules): string[] {
  const {
    git,
    sandbox,
    sharing,
    teamAccounts,
    maintainersEdit,
    boardMovers,
    blueprints,
    review,
    fix,
    recording,
    split,
    login,
  } = rules
  const { protectDefault, pushOptions } = git
  return [
    protectDefault.value === "off" && "Os agentes podem publicar direto no branch padrão, sem revisão.",
    protectDefault.value === "tasks" && "Nas sandboxes das pessoas, dá para publicar direto no branch padrão.",
    pushOptions.value === "off" &&
      protectDefault.value === "off" &&
      git.protected.value.length === 0 &&
      "Nas tarefas, o agente pode abrir um MR por fora da plataforma, sem dizer que foi ele.",
    maintainersEdit.value && "Os maintainers fazem agentes agirem com a conta dos colegas.",
    teamAccounts.anyRepo.value && "Uma conta de time pode alcançar todos os repositórios.",
    blueprints.blockFrom.value === "never" &&
      "Uma imagem com falha crítica, já corrigida por quem fez o pacote, só gera um aviso.",
    review.forkLogin.value &&
      "O login do agente vai à revisão do código de um fork, que qualquer pessoa pode ter escrito.",
    (split.maxParts.value > SPLIT_FACTORY.maxParts || split.parallel.value > SPLIT_FACTORY.parallel) &&
      "Uma tarefa dividida pode pôr mais agentes para trabalhar do que numa instalação nova.",
    fix.pipelineFiles.value &&
      "Ao corrigir o CI, o agente pode mudar os arquivos do pipeline, e com eles o que é verificado.",
    sandbox.publishPrints.value &&
      "O agente pode publicar prints no MR sem ninguém olhar antes, e uma imagem pode mostrar um segredo.",
    !sandbox.confirmLogin.value &&
      "Um agente pode trocar o login da pessoa pelo de outra conta sem ela ser perguntada.",
    sandbox.editor.value &&
      "As pessoas abrem as sandboxes delas no editor da própria máquina, e podem copiar os arquivos para ela.",
    sandbox.webEditor.value &&
      "As pessoas editam o código das sandboxes delas numa aba do navegador e o enviam ao repositório, num ambiente à parte.",
    boardMovers.value && "Um gatilho pode obedecer a qualquer pessoa que mova cartões no quadro.",
    sharing.outsideTeam.value && "Dá para convidar para uma sessão, ou passar um trabalho a, quem é de fora do time.",
    sharing.watch.value &&
      sharing.drive.value &&
      "O dono pode deixar outra pessoa digitar na sessão dele, com as contas dele.",
    sharing.watch.value &&
      sharing.attachments.value &&
      "O dono pode deixar quem acompanha baixar os anexos da sessão, que podem ter segredos.",
    sharing.watch.value &&
      sharing.preview.value &&
      "O dono pode deixar quem acompanha usar a aplicação que roda na sandbox, com o que ela alcança.",
    sharing.chatContent.value &&
      "O que se conversa com os agentes pode sair para o serviço de chat, que o guarda fora da plataforma.",
    recording.enabled.value &&
      "Cada pessoa pode gravar as próprias sessões. Uma senha que aparece na tela, e a plataforma não conhece, fica guardada.",
    recording.keepDays.value > RECORDING_FACTORY.keepDays &&
      `Uma gravação de sessão fica guardada por ${formatDuration(recording.keepDays.value * DAY)}.`,
    login.maxSeconds.value > LOGIN_FACTORY.maxSeconds &&
      `Um login no navegador vale por ${formatDuration(login.maxSeconds.value)}, e um computador esquecido aberto também.`,
    sharing.maxSeconds.value > DAY && "Um convite para uma sessão pode durar mais de um dia.",
  ].filter((text) => text !== false)
}
