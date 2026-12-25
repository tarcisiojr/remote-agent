import type { ScmProvider } from "../scm"
import type { ToolSource, TriggerSource } from "../trigger-source"

/** O que a pessoa pode fazer num recurso (ex.: "sandbox:open"), decidido pela API. */
interface Permitted {
  can: string[]
}

/** De quem é um recurso; sem time, é só do dono. */
interface Owned {
  ownerId?: string
  ownerName?: string
  teamId?: string
}

/** Sessão (tmux) dentro de uma sandbox. */
export interface SessionInfo {
  name: string
  /** Assunto da sessão, quando o agente informa um. */
  title?: string
  /** Agente em segundo plano, ainda sem terminal aberto. */
  background?: boolean
  createdAt: string
  lastActivity: string
  /** Quantos terminais estão conectados à sessão agora. */
  attached: number
  /** Últimas linhas com conteúdo da tela da sessão. */
  preview: string[] | null
  /** Por que a sessão precisa da pessoa, se precisa. */
  alert?: { kind: string; text?: string; at: string }
  /** Quem a abriu: a pessoa ou uma automação. Ausente nas anteriores a este registro. */
  mode?: SessionMode
  /** O que o agente faria com um texto agora. Ausente, não se sabe. */
  input?: PromptState
  /** Sugestões que esperam o dono. */
  suggestions?: number
  /** A sessão está sendo gravada pela pessoa. */
  recording?: boolean
}

/** Parado à espera de uma instrução, trabalhando ou à espera de uma resposta da pessoa. */
export type PromptState = "ready" | "busy" | "waiting"

/** Quanto a pessoa participou do trabalho do agente. */
export type SessionMode = "assisted" | "autonomous"

/** Estado do ciclo de vida de uma sandbox. */
export type SandboxState = "provisioning" | "running" | "suspending" | "suspended" | "resuming" | "deleting" | "failed"

/**
 * O que se perdeu com o ambiente removido por fora da plataforma. Só com
 * "workspace" não há o que recuperar.
 */
export type SandboxLoss = "container" | "home" | "workspace"

/** Sandbox como o control plane a descreve: registro + estado ao vivo. */
export interface SandboxInfo extends Owned, Permitted {
  id: string
  /** Do que se trata, escolhido pela pessoa, pelo agente ou pela tarefa. */
  title?: string
  version?: string
  sessions: SessionInfo[] | null
  state?: SandboxState
  blueprint?: string
  /** Time a que o conteúdo do workspace pertence; "*" se veio de mais de um. */
  originTeam?: string
  /** Time com cuja conta de código o conteúdo foi lido: só quem é dele o copia. */
  accountTeam?: string
  repoUrl?: string
  branch?: string
  /** Ao parar, envia o trabalho não commitado a um branch do repositório. */
  saveWip?: boolean
  /** Conta de código que ela usa; só vem para o dono, e vazia se nunca teve uma. */
  connectionId?: string
  connected?: boolean
  /** Por que ela falhou; rodando, o que se perdeu quando o ambiente foi recriado. */
  lastError?: string
  loss?: SandboxLoss
  /** A tarefa dividida de que ela é uma parte. */
  split?: string
  /** Portas TCP abertas na sandbox, que o dono abre no navegador. */
  ports?: number[]
  /** Tamanho do catálogo; ausente, o do blueprint. */
  size?: string
  /** O dono pediu para a limpeza não a apagar. */
  pinned?: boolean
  lifecycle?: Lifecycle
}

/** O próximo passo automático de uma sandbox; vazio, nenhum. */
export interface Lifecycle {
  suspendAt?: string
  /** O que a segura ligada: terminal ou editor aberto, comando rodando, pedido do dono ou agentd sem contato. */
  awake?: "terminal" | "editor" | "busy" | "kept" | "unseen"
  deleteAt?: string
  /** O dono já foi avisado: a data não se adianta mais. */
  deleteNoticed?: boolean
  /** Por que a limpeza não a apaga: fixada, trabalho não enviado ou sem como saber. */
  hold?: "pinned" | "unsent" | "unknown"
  /** Valem os prazos das tarefas concluídas. */
  done?: boolean
  origin?: PolicyOrigin
}

/** De quem é um valor em vigor; "installation" se ninguém o ajustou. */
export type PolicyOrigin = "installation" | "organization" | "team"

/** Tamanho de sandbox do catálogo do administrador. */
export interface SandboxSize {
  name: string
  cpus: number
  memoryMb: number
}

export interface Setting<T> {
  value: T
  origin: PolicyOrigin
}

/** O que vale para as sandboxes de um time, ou para as pessoais. */
export interface Policy extends Record<LimitedTime, Setting<number>> {
  sandboxesPerUser: Setting<number>
  runningPerUser: Setting<number>
  pinnedPerUser: Setting<number>
  sizes: Setting<SandboxSize[]>
  authorship: AuthorshipPolicy
  /** Os maintainers agem no que é dos colegas. */
  maintainersEdit: Setting<boolean>
  /** O que é do time sai pelos webhooks. */
  webhooks: Setting<boolean>
  git: GitPolicy
  sandbox: { [K in keyof SandboxRules]-?: Setting<NonNullable<SandboxRules[K]>> }
  teamAccounts: { enabled: Setting<boolean>; anyRepo: Setting<boolean> }
  /** Um gatilho pode obedecer a quem só move cartões no quadro. */
  boardMovers: Setting<boolean>
  /** As pessoas conectam contas de código com token pessoal. */
  personalTokens: Setting<boolean>
  sharing: SharingPolicy
  blueprints: BlueprintRulesPolicy
  /** O time atingiu o orçamento do mês e não cria sandboxes até `returnsOn` (AAAA-MM-DD). */
  budget?: { month: string; returnsOn: string }
  review: ReviewPolicy
  fix: FixPolicy
  recording: RecordingPolicy
  split: SplitPolicy
  login: { [K in keyof LoginRules]-?: Setting<NonNullable<LoginRules[K]>> }
}

/** O que uma tarefa dividida pode; o que falta herda. O time só desliga e diminui. */
export interface SplitRules {
  enabled?: boolean
  maxParts?: number
  /** Quantas partes trabalham ao mesmo tempo. */
  parallel?: number
}

export interface SplitPolicy {
  enabled: Setting<boolean>
  maxParts: Setting<number>
  parallel: Setting<number>
}

/** O que um revisor de código pode; o que falta herda. O time só desliga e diminui. */
export interface ReviewRules {
  enabled?: boolean
  /** O login e as chaves do agente vão à revisão de um fork. */
  forkLogin?: boolean
  maxDiffKB?: number
  maxMinutes?: number
  maxComments?: number
}

export interface ReviewPolicy {
  enabled: Setting<boolean>
  forkLogin: Setting<boolean>
  maxDiffKB: Setting<number>
  maxMinutes: Setting<number>
  maxComments: Setting<number>
}

/** O que a correção do CI pode; o que falta herda. O time só desliga e diminui. */
export interface FixRules {
  enabled?: boolean
  /** O agente continua depois de mudar os arquivos do pipeline. */
  pipelineFiles?: boolean
  maxAttempts?: number
  logKB?: number
}

export interface FixPolicy {
  enabled: Setting<boolean>
  pipelineFiles: Setting<boolean>
  maxAttempts: Setting<number>
  logKB: Setting<number>
}

/** Se as pessoas podem gravar as próprias sessões, e quanto se guarda; o que falta herda. O time só desliga e diminui. */
export interface RecordingRules {
  enabled?: boolean
  keepDays?: number
  /** O tamanho máximo de cada gravação e o das de uma pessoa somadas. */
  sessionMB?: number
  personMB?: number
}

export type RecordingPolicy = { [K in keyof RecordingRules]-?: Setting<NonNullable<RecordingRules[K]>> }

/** Por que uma gravação parou. */
export type RecordingEnd =
  "stopped" | "session_ended" | "session_full" | "person_full" | "platform_full" | "not_allowed" | "too_many_secrets" | "lost"

/** Uma gravação da pessoa. Pode ser de uma sandbox que não existe mais. */
export interface Recording {
  id: string
  sandboxId: string
  sandboxTitle: string
  session: string
  startedAt: string
  /** Ainda grava; parada, `end` diz por quê. */
  recording: boolean
  end?: RecordingEnd
  bytes: number
  durationMs: number
  expiresAt: string
}

/** A gravação de uma sessão, para a dona dela. */
export interface SessionRecording {
  policy: RecordingPolicy
  /** A instalação tem onde guardar a chave das gravações. */
  available: boolean
  current?: Recording
  /** A última que parou. */
  last?: Recording
}

/** Uma gravação como quem administra a vê: nada diz de que sessão é. */
export interface StoredRecording {
  ownerName: string
  ownerEmail: string
  startedAt: string
  recording: boolean
  bytes: number
  durationMs: number
  expiresAt: string
}

/** A partir de qual gravidade uma falha impede a imagem; em "never", só avisa. */
export type BlockFrom = "never" | "critical" | "high" | "medium"

/** O que impede uma imagem de blueprint ou de agente; o que falta herda. O time só aperta. */
export interface BlueprintRules {
  blockFrom?: BlockFrom
  /** Conta também as falhas que ninguém corrigiu ainda. */
  unfixed?: boolean
  /** Impede a imagem que não se conseguiu verificar. */
  unverified?: boolean
}

export interface BlueprintRulesPolicy {
  blockFrom: Setting<BlockFrom>
  unfixed: Setting<boolean>
  unverified: Setting<boolean>
}

export interface SeverityCounts {
  critical: number
  high: number
  medium: number
  low: number
  /** As que têm correção. */
  fixable: number
}

/** O que se sabe de uma imagem, com as regras do time dela. */
export interface ImageCheck {
  digest?: string
  signedAt?: string
  /** Por que a assinatura não vale. */
  signatureError?: string
  /** Por que não há assinatura a conferir; a imagem não é recusada por isso. */
  signatureNote?: string
  /** Assinada ao atualizar a plataforma, e não ao construir. */
  adopted?: boolean
  /** É a imagem da própria plataforma, que não é impedida. */
  platform?: boolean
  status: "pending" | "scanned" | "unverified"
  /** Por que não foi verificada. */
  reason?: string
  dbAt?: string
  scannedAt?: string
  own: SeverityCounts
  /** As que já vêm da imagem da plataforma. */
  base: SeverityCounts
  excepted: SeverityCounts
  /** Quantas impedem agora. */
  blocking: number
  blockedReason?: string
  /** Quando uma falha nova passa a impedir. */
  blocksAt?: string
}

export interface ImageFinding {
  key: string
  id: string
  package: string
  version: string
  /** A versão que corrige; ausente, ninguém corrigiu ainda. */
  fixed?: string
  severity: string
  group: "own" | "base" | "excepted"
  blocking: boolean
  blocksAt?: string
}

/** Deixa usar uma imagem apesar de uma falha, até uma data. */
export interface ImageException {
  id: string
  scope: "organization" | "blueprint" | "agent"
  targetId?: string
  kind: "vulnerability" | "unverified"
  vulnId?: string
  package?: string
  reason: string
  author: string
  createdAt: string
  expiresAt: string
  revokedBy?: string
  revokedAt?: string
}

export type ImageExceptionRequest = Pick<
  ImageException,
  "scope" | "targetId" | "kind" | "vulnId" | "package" | "reason"
> & {
  days: number
}

/** A situação da verificação e da assinatura das imagens. */
export interface ImageSecurity {
  /** Impressão digital da chave; ausente sem cofre. */
  signingKey?: string
  scanner: boolean
  dbAt?: string
  dbOld?: boolean
  dbTriedAt?: string
  dbError?: string
  base: ImageCheck
  /** A imagem do navegador das sandboxes; ausente se a instalação não o oferece. */
  browser?: ImageCheck
  /** A do editor no navegador, idem. */
  webEditor?: ImageCheck
}

/** Uma imagem construída aqui que nada usa. */
export interface ImageLeftover {
  ref: string
  /** O espaço só dela; zero se ela o divide com outra da lista. */
  bytes: number
  since: string
  /** Quando a limpeza a apaga; ausente se ela só relata. */
  deletesAt?: string
}

/** A recuperação do disco do registry do cluster. */
export interface DiskRecovery {
  /** O chart deixa a plataforma parar o registry. */
  available: boolean
  hour?: number
  timeZone?: string
  pending: boolean
  pendingBytes: number
  requestedAt?: string
  stoppedAt?: string
  lastAt?: string
  error?: string
  /** Por que não se sabe se a última recuperação deu certo. */
  doubt?: string
  /** A plataforma parou de tentar na hora marcada: o disco não voltou nas últimas vezes. */
  paused: boolean
}

/** O que a plataforma faz com as imagens sem uso, e a última lista. */
export interface ImageCleanup {
  /** Falso quando as imagens ficam num registry externo. */
  supported: boolean
  mode: "off" | "report" | "delete"
  waitDays: number
  lastRunAt?: string
  lastError?: string
  leftovers: ImageLeftover[]
  totalBytes: number
  /** Ausente onde apagar a imagem já devolve o espaço. */
  disk?: DiskRecovery
}

export interface CleanupSettings {
  mode: ImageCleanup["mode"]
  /** Sem ela, o registry só para quando alguém pede. */
  compactHour?: number
  timeZone?: string
}

/** Para quais sandboxes uma regra vale: nenhuma, as das tarefas ou todas. */
export type Level = "off" | "tasks" | "all"

/** Onde se publica código; o que falta herda. O time só fecha mais. */
export interface GitRules {
  /** Onde não se publica direto no branch padrão. */
  protectDefault?: Level
  /** Outros branches: "release/1.0" ou "release/*". Os do time se somam. */
  protected?: string[]
  /** Onde se recusam as opções de "git push -o". */
  pushOptions?: Level
}

export interface GitPolicy {
  protectDefault: Setting<Level>
  protected: Setting<string[]>
  pushOptions: Setting<Level>
}

/** O que uma sandbox pode ter; o que falta herda. O time só desliga. */
export interface SandboxRules {
  docker?: boolean
  preview?: boolean
  /** O navegador sem tela que o agente usa, nos blueprints que o ligam. */
  browser?: boolean
  /** As sandboxes do time recebem as variáveis dele. */
  teamVariables?: boolean
  /** As tarefas de gatilhos e agendamentos recebem as variáveis da pessoa que o dono escolher. */
  taskVariables?: boolean
  /** O agente publica prints no MR da tarefa, nos gatilhos que o ligam. De fábrica, não. */
  publishPrints?: boolean
  /** A pessoa abre a sandbox dela no editor da própria máquina, por SSH. De fábrica, não. */
  editor?: boolean
  /** Por quanto tempo cada acesso do editor vale. O time só encurta. */
  editorSeconds?: number
  /** A pessoa abre um editor de código numa aba, num ambiente à parte da sandbox. De fábrica, não. */
  webEditor?: boolean
  /** Por quanto tempo cada editor no navegador vale. O time só encurta. */
  webEditorSeconds?: number
  /** A memória de cada editor no navegador, em MB. O time só diminui. */
  webEditorMemoryMb?: number
  /** Pergunta à pessoa quando o login de um agente muda de conta. De fábrica, sim; o time só liga. */
  confirmLogin?: boolean
}

/** Uma máquina ligada à sandbox pelo ra-editor. */
export interface EditorAccess {
  id: string
  /** Sistema e arquitetura, como "darwin/arm64". Quem diz é o programa. */
  device?: string
  startedAt: string
  expiresAt: string
  /** Conexões abertas agora: um editor abre mais de uma. */
  connections: number
  lastUsedAt?: string
}

export interface SandboxEditors {
  allowed: Setting<boolean>
  seconds: Setting<number>
  /** Quantos acessos a sandbox pode ter. */
  limit: number
  accesses: EditorAccess[]
}

/** O que falta à instalação para oferecer o editor no navegador: o domínio de preview ou a imagem. */
export type WebEditorMissing = "domain" | "image"

export interface WebEditor {
  id: string
  status: "starting" | "ready" | "ended"
  /** A página que leva ao editor pronto. */
  url?: string
  expiresAt?: string
  /** Por que ele acabou. */
  reason?: string
}

/** O editor no navegador de uma sandbox, e o que as regras deixam. */
export interface SandboxWebEditor {
  allowed: Setting<boolean>
  seconds: Setting<number>
  memoryMb: Setting<number>
  /** Quanto ele espera sem ninguém antes de se encerrar. */
  idleSeconds: number
  missing?: WebEditorMissing
  editor?: WebEditor
}

/** Quantos editores no navegador estão abertos agora. */
export interface WebEditorUse {
  editors: number
  missing?: WebEditorMissing
}

export interface EditorCode {
  code: string
  expiresAt: string
}

export interface EditorDownload {
  /** "ra-editor-darwin-arm64". */
  name: string
  sha256: string
}

/** Modelo de ambiente para criar sandboxes. */
export interface Blueprint extends Permitted {
  id: string
  name: string
  description: string
  sessionInit: string
  memoryMb: number
  source: "builtin" | "snapshot"
  /** Só o dono vê, ou o time dele; com `repo`, foi preparado por um agente. */
  private?: boolean
  teamId?: string
  repo?: string
  /** Versão editada em vigor; ausente se nunca foi editado. */
  version?: number
  /** Por que as regras impedem abrir sandboxes dele; só vem na lista. */
  blocked?: string
  /** O que a manutenção espera de quem edita; só vem na lista. */
  attention?: "rejected" | "paused"
}

/** Edição de um blueprint. Vale a mais recente que estiver pronta. */
export interface BlueprintVersion {
  version: number
  devcontainer: string
  dockerfile: string
  status: "building" | "scanning" | "testing" | "ready" | "blocked" | "rejected" | "failed"
  /** Ausente enquanto não há imagem. */
  imageCheck?: ImageCheck
  /** Saída da construção; só vem na versão mais recente. */
  log?: string
  /** Refeita pela plataforma, com os mesmos arquivos. */
  automatic?: boolean
  author: string
  createdAt: string
}

/** Blueprint com os arquivos que o definem. */
export interface BlueprintDetail extends Blueprint {
  devcontainer: string
  dockerfile: string
  /** Última versão salva, que pode não estar em vigor; 0 se não houver. */
  latestVersion: number
  versions: BlueprintVersion[]
  editable: boolean
  /** A instalação constrói imagens a partir de Dockerfile. */
  canBuild: boolean
  baseImage: string
  /** O que se sabe da imagem em vigor. */
  imageCheck?: ImageCheck
}

/** Como um blueprint é mantido. */
export interface BlueprintUpkeep {
  /** Cada versão nova só vale depois de passar num teste. */
  test: boolean
  /** Refaz a imagem sozinha, e publica o que passar no teste. */
  refresh: boolean
  /** O último horário escolhido fica mesmo com a atualização desligada. */
  cron?: string
  timeZone?: string
  nextRunAt?: string
  /** Refaz também quando surge a correção de uma falha da imagem. */
  onFix: boolean
  /** Também leva o workspace salvo ao código de agora, e o salva de novo. */
  workspace: boolean
  /** Há o que atualizar: um Dockerfile em vigor ou um workspace salvo. */
  refreshable: boolean
  /** O blueprint guarda um workspace, salvo de uma sandbox. */
  saved: boolean
  /** Os arquivos que uma atualização roda: quem empresta a conta os lê antes de aceitar. */
  inForce?: { version: number; devcontainer: string; dockerfile: string; digest: string }
  /** Por que as atualizações pararam; ausente, seguem. */
  paused?: { reason: "person" | "account" | "failures" | "changed" | "workspace"; message: string }
  /** Os comandos do teste, do devcontainer.json em vigor. */
  checks: string[]
  /** O que o teste clona; só para quem edita. */
  repoUrl?: string
  branch?: string
  /** Só para a pessoa responsável. */
  connectionId?: string
  /** O teste nunca abre com a vaga de quem vê: o limite, de cada pessoa ou do time, é de uma ligada. */
  noRoom?: "person" | "team"
  /** Quem empresta a conta de código; ausente, ninguém ainda. */
  responsible?: { name: string; me: boolean }
  editable: boolean
}

export interface BlueprintUpkeepRequest {
  test: boolean
  /** Exige `test`; quem liga empresta a própria conta. */
  refresh: boolean
  cron: string
  timeZone: string
  onFix: boolean
  /** Exige `refresh`, `repoUrl` e um workspace salvo; sem Dockerfile, é o que há para atualizar. */
  workspace: boolean
  repoUrl: string
  branch: string
  /** Uma conta de quem pede; vazio, a plataforma escolhe entre as dela. */
  connectionId?: string
  /** Põe quem pede como responsável, ou confirma e retoma o que parou. */
  assume?: boolean
  /** O `inForce.digest` que a pessoa leu; sem ele, ligar, assumir ou retomar é recusado. */
  filesDigest?: string
}

/** O disco que o workspace salvo de um blueprint usa. */
export interface SavedWorkspace {
  bytes: number
  /** Uma cópia divide o disco com o original: só o que muda ocupa mais. */
  shared: boolean
}

/** Uma rodada da manutenção; há no máximo uma em curso por blueprint. */
export interface BlueprintRun {
  id: string
  kind: "test" | "image" | "workspace"
  reason: "edit" | "schedule" | "fix" | "manual"
  /** Os quatro últimos são finais. */
  state:
    "queued" | "building" | "scanning" | "waiting" | "testing" | "saving" | "done" | "failed" | "canceled" | "skipped"
  /** 0 é o blueprint original. */
  version: number
  commit?: string
  /** Por que falhou ou foi pulada; em "waiting", o que o teste espera. */
  error?: string
  /** O fim da saída; só vem no detalhe, para quem edita. */
  log?: string
  createdAt: string
  startedAt?: string
  finishedAt?: string
}

/** Pedido de edição; `baseVersion` é a versão aberta no editor. */
export interface UpdateBlueprintRequest {
  devcontainer: string
  dockerfile: string
  baseVersion: number
  /** O repositório do teste que a pessoa viu; exigido se outra o escolheu. */
  testRepo?: string
}

/** Blueprint sugerido pelo agente de uma sandbox, à espera de aprovação. */
export interface BlueprintProposal {
  id: string
  sandboxId: string
  name: string
  description: string
  /** Instruções que todo agente do blueprint receberia. */
  context: string
  /** Script rodado a cada início das sandboxes; vazio mantém o de origem. */
  setup: string
  /** Presente quando a proposta muda um blueprint que já existe. */
  blueprintId?: string
  devcontainer?: string
  dockerfile?: string
  createdAt: string
}

/** Usuário autenticado. */
export interface Me extends Permitted {
  id: string
  email: string
  name: string
  role: Role
  /** Conta com senha da própria plataforma. */
  local?: boolean
  teams: MyTeam[]
}

export type Role = "admin" | "auditor" | "dev"

export type TeamRole = "maintainer" | "member"

/** Time de que a pessoa participa. */
export interface MyTeam extends Permitted {
  id: string
  name: string
  role: TeamRole
}

/** Regras que a organização define e cada time só pode restringir. */
export interface TeamPolicy {
  /** Os maintainers também mudam e põem para rodar o que é dos colegas, com a conta deles. */
  maintainersEdit: boolean
  /** O que é do time não sai pelos webhooks dele nem pelos pessoais. */
  noWebhooks?: boolean
  /** Só na organização: os times podem ter contas de código. Ausente, não podem. */
  teamAccounts?: boolean
  /** Só na organização: a lista de uma conta de time pode ser "todos". */
  teamAccountsAnyRepo?: boolean
  /** Só nos times: recusa as contas de time que a organização permite. */
  noTeamAccounts?: boolean
  /** Deixa um gatilho aceitar comandos de quem só move cartões no quadro. Só vale na organização. */
  boardMovers?: boolean
  /** Só na organização: recusa token pessoal novo nas contas das pessoas. */
  personalTokensOff?: boolean
  /** O time não deixa, mesmo com a organização deixando. */
  noBoardMovers?: boolean
  /** Só nos times. */
  limits?: TeamLimits
  /** Ausente ao salvar, fica como está. */
  authorship?: Authorship
  /** Ausente ao salvar, fica como está. */
  sharing?: Sharing
  /** Ausente ao salvar, fica como está. */
  git?: GitRules
  /** Ausente ao salvar, fica como está. */
  sandbox?: SandboxRules
  /** Ausente ao salvar, fica como está. */
  blueprints?: BlueprintRules
  /** Ausente ao salvar, fica como está. */
  review?: ReviewRules
  fix?: FixRules
  /** Ausente ao salvar, fica como está. */
  recording?: RecordingRules
  split?: SplitRules
  /** Só na organização. Ausente ao salvar, fica como está. */
  login?: LoginRules
}

/** Até quando vale um login no navegador, em segundos; o que falta herda. */
export interface LoginRules {
  maxSeconds?: number
  /** Zero não limita o tempo sem uso. */
  idleSeconds?: number
  secondFactor?: SecondFactorRule
}

/** De quem entra com senha a organização exige o segundo fator. */
export type SecondFactorRule = "optional" | "admins" | "everyone"

/** O segundo fator da própria conta. */
export interface SecondFactor {
  enabled: boolean
  since?: string
  /** Quantos códigos de recuperação ainda servem. */
  recoveryLeft: number
  /** A organização o exige desta conta. */
  required: boolean
}

/** Uma chave nova para o aplicativo de códigos; só vale depois de confirmada. */
export interface NewFactor {
  secret: string
  /** O conteúdo do QR code. */
  uri: string
}

/** Códigos de recuperação, que só aparecem uma vez. */
export interface RecoveryCodesIssued {
  recoveryCodes: string[]
  /** O segundo fator foi ligado no login, mas o login não terminou: falta entrar de novo. */
  loginAgain?: boolean
}

/** Quanto falta para o login deste navegador acabar, em segundos. */
export interface LoginTime {
  endsIn: number
  /** Ausente sem limite de tempo sem uso. */
  idleIn?: number
  idleSeconds: number
}

/** O login de um agente, o mesmo em todas as sandboxes da pessoa. */
export interface AgentLogin {
  agent: string
  name: string
  /**
   * apart: o agente não divide o login entre as sandboxes. unchecked: divide, e a plataforma não
   * sabe ler de que conta ele é. none: não há login, ou ninguém o viu
   * ainda. unknown: o login não diz de que conta é. asked: mudou de conta, e espera a pessoa.
   */
  state: "apart" | "unchecked" | "none" | "unknown" | "known" | "asked"
  /** Vazia, o login não diz de que conta é. */
  account: string
  previous?: string
  /** Não havia login antes: a pessoa apagou o anterior. */
  fresh?: boolean
  /** No lugar do login há o que nenhum agente grava: só dá para apagar. */
  odd?: boolean
  askedAt?: string
  seenAt?: string
  /** Como ver o id da conta no agente. */
  hint?: string
}

export interface AgentLogins {
  /** Se a troca de conta espera a pessoa em alguma sandbox dela. */
  confirm: Setting<boolean>
  items: AgentLogin[]
}

/** Um navegador em que a pessoa entrou. */
export interface LoginPlace {
  id: string
  /** "Chrome no macOS"; vazio se o navegador não se identificou. */
  device: string
  createdAt: string
  lastSeenAt: string
  endsAt: string
  current: boolean
}

/** Quem pode acompanhar a sessão de quem; o que falta herda. O time só restringe. */
export interface Sharing {
  /** O dono pode convidar alguém para ver uma sessão. */
  watch?: boolean
  /** Quem acompanha pode sugerir, se o convite disser. */
  suggest?: boolean
  /** O dono pode mostrar as mudanças da sandbox a quem acompanha. */
  changes?: boolean
  /** O dono pode mostrar os anexos da sessão a quem acompanha. */
  attachments?: boolean
  /** O dono pode deixar quem acompanha abrir uma porta da sandbox. */
  preview?: boolean
  /** O que se conversa com o agente pode sair para os serviços de chat. */
  chatContent?: boolean
  /** O dono pode passar o trabalho de uma sandbox a outra pessoa. */
  handoff?: boolean
  /** Também quem não divide um time com o dono. */
  outsideTeam?: boolean
  /** O dono pode dar o controle da sessão a quem a acompanha. */
  drive?: boolean
  /** O maior prazo do controle. */
  driveSeconds?: number
  /** Quanto o dono pode ficar sem usar a plataforma antes de o controle acabar. */
  driveIdleSeconds?: number
  /** O maior prazo de um convite. */
  maxSeconds?: number
}

/** O que vale para compartilhar, com a origem de cada valor. */
export interface SharingPolicy {
  watch: Setting<boolean>
  /** Só tem efeito com `watch`. */
  suggest: Setting<boolean>
  /** Só tem efeito com `watch`. */
  changes: Setting<boolean>
  /** Só tem efeito com `watch`. */
  attachments: Setting<boolean>
  /** Só tem efeito com `watch`, e onde o preview das sandboxes é permitido. */
  preview: Setting<boolean>
  chatContent: Setting<boolean>
  handoff: Setting<boolean>
  outsideTeam: Setting<boolean>
  /** Só tem efeito com `watch`. */
  drive: Setting<boolean>
  driveSeconds: Setting<number>
  driveIdleSeconds: Setting<number>
  maxSeconds: Setting<number>
}

/** O que a pessoa convidada pode fazer: só ver, ou também sugerir. */
export type ShareLevel = "watch" | "suggest"

/** O trabalho de uma sandbox oferecido a outra pessoa, como quem o ofereceu o vê. */
export interface HandoffOffer {
  id: string
  name: string
  email: string
  branch: string
  commit: string
  createdAt: string
  expiresAt: string
}

/** Se o trabalho da sandbox pode ser passado adiante, e a oferta que espera. */
export interface HandoffOverview {
  policy: SharingPolicy
  /** Por que esta sandbox não pode; ausente, pode. */
  blocked?: string
  offer?: HandoffOffer
}

export interface HandoffRequest {
  email: string
  /** O branch e o commit que a pessoa viu: se mudaram, ela confere de novo. */
  branch: string
  commit: string
  summary: string
  /** O que não foi enviado fica para trás. */
  leaveUnsent?: boolean
}

/** Um trabalho que outra pessoa quer passar a esta. */
export interface ReceivedHandoff {
  id: string
  ownerName: string
  title: string
  repoUrl: string
  branch: string
  commit: string
  summary: string
  createdAt: string
  expiresAt: string
  /** Os times em que a sandbox nova pode ficar; vazio é nenhum. Ausente, a escolha é livre. */
  teams?: string[]
}

/** Em que ponto está uma tarefa dividida; "proposed" é a que um agente propôs e a pessoa não confirmou. */
export type SplitState = "proposed" | "running" | "joining" | "done" | "canceled"

export type PartState = "waiting" | "starting" | "running" | "done" | "failed" | "skipped" | "canceled"

/** Uma parte de uma tarefa dividida, ou a etapa que as junta (`key` "join"). */
export interface SplitPart {
  key: string
  title: string
  text?: string
  state: PartState
  attempt: number
  /** Por que ela espera ou falhou. */
  detail?: string
  sandboxId?: string
  /** Ausente, a sandbox não existe mais. */
  sandboxState?: SandboxState
  /** A sessão do agente, se está aberta. */
  session?: string
  alert?: SessionInfo["alert"]
  /** O que o agente disse que fez. */
  summary?: string
  branch?: string
  /** Onde o branch ficou; ausente numa parte pronta, ela não mudou nada. */
  commit?: string
  changeUrl?: string
  /** Os MRs ou PRs das tentativas anteriores: refazer não os fecha. */
  pastChanges?: string[]
  startedAt?: string
  openedAt?: string
  endedAt?: string
  paused?: boolean
  released?: boolean
}

export interface Split {
  id: string
  teamId?: string
  state: SplitState
  /** Voltou de um backup: nada anda até a pessoa mandar continuar. */
  held?: boolean
  title: string
  /** O que vale para todas as partes. */
  goal?: string
  /** A sandbox de onde ela saiu. */
  parent?: string
  byAgent?: boolean
  /** Um MR ou PR por parte, sem a etapa que as junta. */
  separate?: boolean
  repoUrl: string
  base?: string
  blueprint: string
  size?: string
  agent?: string
  permissionMode: string
  variables: VariableChoice
  parts: SplitPart[]
  join?: SplitPart
  /** Os branches prontos que ficaram sem MR porque a sandbox foi apagada: a plataforma não os abre. */
  leftOut?: string[]
  /** Terminou, e ainda há sandbox desligando. */
  stopping?: boolean
  /** Só vem na tarefa aberta, e se há preço. */
  cost?: SandboxCost
  createdAt: string
  updatedAt: string
}

/** O que a pessoa escreve ao dividir uma tarefa ou ao confirmar a proposta de um agente. */
/** A conta das sandboxes da pessoa para uma divisão nova. */
export interface SplitRoom {
  /** As que ela vai criar, com a da etapa final. */
  need: number
  /** As que a pessoa já tem, também as suspensas. */
  have: number
  /** As que as outras divisões em andamento ainda vão criar. */
  reserved: number
  limit: number
  /** Quantas faltam; zero, cabe. */
  missing: number
}

export interface SplitRequest {
  title: string
  goal?: string
  parts: { title: string; text: string }[]
  separate?: boolean
  base?: string
  /** Do repositório ao tamanho, só ao criar: na proposta, valem os da sandbox de origem. */
  repoUrl?: string
  connectionId?: string
  teamId?: string
  blueprint?: string
  size?: string
  agent?: string
  permissionMode?: string
  variables?: VariableChoice
}

export type PartAction = "retry" | "skip" | "finish"

export type HandoffAcceptance = Pick<CreateSandboxRequest, "connectionId" | "teamId" | "size"> & { blueprint?: string }

/** O resumo com que uma sandbox nasceu. */
export interface SandboxBrief {
  fromName: string
  text: string
  createdAt: string
}

/** Convite para acompanhar uma sessão, como o dono o vê. */
export interface SessionShare {
  id: string
  userId: string
  name: string
  email: string
  teamId?: string
  level: ShareLevel
  /** Convidada pelo nome, e não por um time inteiro. */
  byName: boolean
  /** Vê as mudanças da sandbox. */
  changes: boolean
  /** Vê e baixa os anexos da sessão. */
  attachments: boolean
  /** A porta da sandbox que a pessoa abre no navegador; ausente, nenhuma. */
  previewPort?: number
  expiresAt: string
  /** A pessoa está vendo a sessão agora. */
  watching: boolean
  /** Ausente, a pessoa não está no controle da sessão. */
  control?: SessionControl
}

/** O controle de uma sessão, dado pelo dono a quem a acompanha. */
export interface SessionControl {
  expiresAt: string
  /** A pessoa já o assumiu. */
  connected: boolean
  /** Em quantos segundos ele acaba se o dono não usar a plataforma. Só vem na lista de convites. */
  idleIn?: number
}

export interface SessionShares {
  policy: SharingPolicy
  shares: SessionShare[]
  /** As que esperam resposta, da mais antiga à mais nova. */
  suggestions: Suggestion[]
  /** A sandbox é de antes dos anexos por sessão, e não os mostra a ninguém. */
  attachmentsOutdated: boolean
  /** As portas abertas na sandbox agora. */
  ports: number[]
}

/** Texto que alguém escreveu para o agente. Só chega a ele se o dono da sessão aceitar. */
export interface Suggestion {
  id: string
  /** Quem sugeriu. */
  name: string
  /** A linha inteira que o agente recebe. */
  text: string
  /** Identifica o texto: quem aceita o devolve. */
  digest: string
  state: "pending" | "accepted" | "refused" | "expired" | "withdrawn"
  /** Se foi aceita, o que houve no terminal. */
  delivery?: "sending" | "sent" | "unsent" | "unknown" | "copied"
  createdAt: string
  expiresAt: string
  answeredAt?: string
}

export interface SuggestionAcceptance {
  digest: string
  /** A pessoa confirma que a linha do terminal está vazia. */
  lineEmpty?: boolean
  /** A pessoa vai colar o texto: nada é digitado. */
  copied?: boolean
}

/** Um convite a uma pessoa, pelo e-mail, ou a todos de um time. */
/** Sem `seconds`, fica o prazo do convite que a pessoa já tem. */
export type ShareRequest = { level?: ShareLevel } & (
  { email: string; seconds?: number } | { teamId: string; seconds: number }
)

/** O que o dono mostra além da tela. */
export type SharePart = "changes" | "attachments" | "preview"

/** O que muda no que um convite, ou todos os de um time, mostra. O que não vai fica como está. */
export type ShareAccess = {
  changes?: boolean
  attachments?: boolean
  /** A porta que a pessoa passa a abrir; zero fecha o preview. */
  previewPort?: number
} & ({ shareId: string } | { teamId: string })

/** Arquivo da pasta de anexos da sessão. */
export interface SharedAttachment {
  id: string
  name: string
  size: number
  at: string
}

/** Sessão de outra pessoa que se pode acompanhar. */
export interface SharedSession {
  id: string
  sandboxTitle: string
  session: string
  ownerName: string
  expiresAt: string
  /** Quem recebeu pode escrever sugestões. */
  canSuggest: boolean
  /** Quem recebeu vê as mudanças da sandbox. */
  canSeeChanges: boolean
  /** Quem recebeu vê e baixa os anexos da sessão. */
  canSeeAttachments: boolean
  /** A porta que quem recebeu pode abrir no navegador; ausente, nenhuma. */
  previewPort?: number
  /** Algum programa atende nessa porta agora. */
  previewUp: boolean
  /** Até quando quem recebeu pode conduzir a sessão, se o dono deixou. */
  controlUntil?: string
  /** O dono está gravando a sessão. */
  recording: boolean
}

/** As partes da autoria que se ligam e desligam. */
export type AuthorshipPart = "commit" | "mergeRequest" | "comment" | "sessionLink"

/** Como o trabalho do agente aparece no git; o que falta herda, e o padrão é ligado. */
export interface Authorship extends Partial<Record<AuthorshipPart, boolean>> {
  /** Posta nos MRs do agente; vazia, nenhuma. */
  label?: string
  /** Deixa cada time escolher. Só vale na organização. */
  teamsChange?: boolean
}

/** A autoria em vigor, com a origem de cada valor. */
export interface AuthorshipPolicy extends Record<AuthorshipPart, Setting<boolean>> {
  label: Setting<string>
  teamsChange: boolean
}

/** Tempos que o time pode encurtar. */
export type LimitedTime =
  "idleSuspend" | "doneSuspend" | "doneKeep" | "keepSuspended" | "keepOnMax" | "agentTokenTTL" | "printKeep"

/** O que o time aperta; ausente, herda da organização. Zero não é herdar. */
export interface TeamLimits extends Partial<Record<LimitedTime, number>> {
  /** Nomes dos tamanhos que o time usa. */
  sizes?: string[]
}

export interface Organization {
  name: string
  policy: TeamPolicy
  /** Muda com o nome e as regras. Enviada ao salvar, recusa quem não viu a última mudança. */
  revision?: string
}

/** De onde vêm as regras a comparar: um perfil pronto ou o texto de um arquivo. */
export type PolicySource = { profile: PolicyProfile } | { file: string }
export type PolicyProfile = "standard" | "restricted"

/** Uma regra de segurança que muda, pelo nome dela na API: "git.protected". */
export interface PolicyChange {
  rule: string
  from: unknown
  to: unknown
  /** "changed" é a que não tem um lado: só muda como o agente se identifica. Quem decide é o control plane. */
  direction: "loosened" | "tightened" | "changed"
}

/** O que muda se um arquivo ou perfil for aplicado. */
export interface PolicyComparison {
  /** Aplicar exige a da comparação: se as regras mudaram desde então, 409. */
  revision: string
  changes: PolicyChange[]
  /** As que o arquivo não traz: ficam como estão. */
  kept: { rule: string; value: unknown }[]
  /** As que já são mais fechadas que no Restrito, que só fecha: também ficam. */
  stricter: { rule: string; value: unknown }[]
  /** Quantas já têm o valor do arquivo. */
  same: number
  /** Quantos blueprints em uso deixariam de abrir sandboxes novas, pela imagem que têm. */
  blockedBlueprints: number
  /** Aplicar será recusado: a regra exige de quem compara um segundo fator que ele ainda não tem. */
  needsOwnFactor: boolean
}

/** As regras de segurança da organização num arquivo. */
export interface PolicyDocument {
  format: string
  version: number
  scope: string
  rules: Record<string, unknown>
}

export interface Team extends Permitted {
  id: string
  name: string
  policy: TeamPolicy
  /** Como a da organização. */
  revision?: string
  /** Quantas pessoas. */
  members: number
}

export interface TeamMember {
  userId: string
  name: string
  email: string
  role: TeamRole
  /** Entrou pelo grupo do provedor de login. */
  fromGroup?: boolean
  /** O grupo ainda responde por ela, que só muda ou sai por ele. */
  fixed?: boolean
  /** Os grupos que a mantêm no time, quando vêm do SCIM. */
  via?: string[]
}

/** O que a tela de login oferece. */
export interface LoginOptions {
  /** Login com e-mail e senha da própria plataforma. */
  local: boolean
  /** SSO definido na instalação. */
  sso: boolean
  providers: { id: string; name: string; kind: LoginProviderKind }[]
}

export type LoginProviderKind = "google" | "oidc"

/** Provedor de login cadastrado pelo administrador. */
export interface LoginProvider {
  id: string
  name: string
  kind: LoginProviderKind
  issuerUrl: string
  clientId: string
  /** Domínios e e-mails aceitos; vazio aceita todos do provedor. */
  allowed: string[]
  /** Papel do provedor que dá acesso de administrador. */
  adminRole: string
  /** O token precisa declarar um destes níveis de autenticação; vazio não exige. */
  requireAcr: string[]
  /** O mesmo, com os métodos usados. */
  requireAmr: string[]
  enabled: boolean
}

/** Dados para salvar um provedor; sem `clientSecret`, o atual é mantido. */
export type LoginProviderInput = Omit<LoginProvider, "id"> & { clientSecret?: string }

/** O SSO da instalação, onde se pede o ID de um provedor. */
export const SSO_PROVIDER = "sso"

export interface GroupLink {
  /** Como o provedor escreve o grupo. */
  group: string
  /** No SCIM, o grupo recebido que alguém escolheu com esse nome; ausente, ninguém escolheu. */
  groupId?: string
  teamId: string
  role: TeamRole
}

/** Por que um membro do grupo não entra no time. */
export type MemberState = "unknown" | "conflict" | "off" | "waiting"

/** Um grupo que o provedor mandou por SCIM. */
export interface ReceivedGroup {
  id: string
  name: string
  members: number
  /** Quantos não entram, por motivo; `issues` traz os primeiros. */
  pending: Partial<Record<MemberState, number>>
  issues: { state: MemberState; name: string }[]
}

/** Que times e papéis os grupos de um provedor dão. */
export interface LoginGroupsInput {
  /** De onde vêm os grupos: do token de cada login, ou do provedor, na hora. Só uma vale. */
  source: "login" | "scim"
  /** O campo do token com os grupos; vazio, eles não valem. */
  claim: string
  /** Grupo que dá o papel de administrador; vazio, nenhum. */
  adminGroup: string
  /** No SCIM, o grupo recebido que dá o papel. */
  adminGroupId?: string
  links: GroupLink[]
  /** A que a pessoa viu: se as regras ou o endereço do provedor mudaram desde então, o servidor recusa. */
  revision?: string
}

export interface LoginGroups extends LoginGroupsInput {
  provider: string
  revision: string
  /** O provedor pode mandar grupos por SCIM agora. */
  scim: boolean
  received: ReceivedGroup[]
  /** Os grupos não valem agora: a instalação não tem mais o login, o provedor passou a ser outro, ele ou o SCIM está desligado. */
  stopped?: "absent" | "moved" | "disabled" | "scim_off"
  /** Por que o último login veio sem os grupos; some quando um deles volta a trazê-los. */
  problem?: string
  problemAt?: string
}

/** Por que uma pessoa do SCIM pede a atenção de quem administra. */
export type DirectoryProblem = "waiting" | "conflict" | "lost" | "restored" | "unmanaged" | "other_account"

/** Token com que o provedor de login manda pessoas. */
export interface DirectoryToken {
  id: string
  hint: string
  createdAt: string
  /** Ausente, não vence. */
  expiresAt?: string
  lastUsedAt?: string
}

export interface DirectoryInput {
  enabled: boolean
  /** O campo do ID token que traz o mesmo valor do `externalId`. */
  claim: string
  /** Quantas pessoas o provedor desliga por hora; 0 não limita. */
  maxBlocksPerHour: number
  /** Quantas pessoas os grupos dele tiram de times por hora; 0 não limita. */
  maxLeavesPerHour: number
}

/** O SCIM de um provedor de login: quem ele manda, e com que token. */
export interface Directory extends DirectoryInput {
  provider: string
  /** O endereço que se cola no provedor. */
  url: string
  /** O SCIM não vale agora: a instalação não tem mais o login, ou o provedor passou a ser outro. */
  stopped?: "absent" | "moved"
  lastChangeAt?: string
  /** A última recusa. */
  problem?: string
  problemAt?: string
  tokens: DirectoryToken[]
  /** Quantas pessoas ele mandou, e quantas desligou. */
  total: number
  off: number
  /** Até 50 de cada situação; `pending` diz quantas são. */
  attention: { problem: DirectoryProblem; name: string; email: string; userId?: string }[]
  pending: Partial<Record<DirectoryProblem, number>>
}

export interface Person {
  id: string
  name: string
  email: string
  role: Role
  /** "local", "sso" ou o ID do provedor. */
  origin: string
  /** O papel vem do provedor e não muda por aqui. */
  roleFixed: boolean
  disabled: boolean
  /** Entra com senha e código. */
  secondFactor: boolean
  /** Quem bloqueou foi o provedor de login, por SCIM. */
  blockedByProvider?: boolean
  /** O provedor a mandou por SCIM: só ele desfaz o próprio bloqueio. */
  managed?: boolean
  createdAt: string
}

/** Formas de entrar e pessoas com acesso. */
export interface Access {
  local: boolean
  /** O login com senha é o único da instalação e não pode ser desligado. */
  localRequired: boolean
  sso: boolean
  callbackUrl: string
  providers: LoginProvider[]
  people: Person[]
}

/** O que mais uma sessão nova pode ter. */
export interface SessionOptions {
  /** Começa com o resumo de quem passou o trabalho; o texto vem do servidor. */
  withBrief?: boolean
  /** Começa com o pedido escolhido ao criar a sandbox, que só serve uma vez. */
  withPrompt?: boolean
  /** A primeira mensagem do agente, que a pessoa leu. */
  prompt?: string
  /** Playbook de onde `prompt` saiu; só conta o uso. */
  playbookId?: string
}

/** Pedido de criação de sandbox. */
export interface CreateSandboxRequest {
  title?: string
  blueprint: string
  repoUrl?: string
  branch?: string
  saveWip?: boolean
  /** Conta de código; ausente, a que o repositório usaria. */
  connectionId?: string
  /** Vazio ou ausente, só a pessoa vê. */
  teamId?: string
  /** Tamanho do catálogo; ausente, o do blueprint. */
  size?: string
  /** Com que a primeira sessão começa. */
  prompt?: string
  /** Playbook de onde `prompt` saiu; só conta o uso. */
  playbookId?: string
}

/** O que o dono decide sobre a vida da sandbox. */
export interface SandboxKeeping {
  /** Vazio volta ao do blueprint; vale ao retomar. */
  size?: string
  pinned?: boolean
  /** Mantém ligada por este tempo mesmo sem uso; 0 volta à regra. */
  keepOnSeconds?: number
}

/** Conta num servidor de código, da pessoa ou de um time (o token nunca volta para a interface). */
export interface Connection {
  id: string
  /** O time dono da conta; ausente, ela é da pessoa. */
  teamId?: string
  provider: ScmProvider
  name: string
  baseUrl: string
  username: string
  /** Grupos ou organizações para os quais ela é a preferida, como "acme/web". */
  scopes: string[]
  /** É a usada no servidor quando nenhum alcance decide. */
  default: boolean
  /** Em quais repositórios a plataforma usa a conta. */
  repositories: RepoRule
  /**
   * Ausente ou "token", um token que a pessoa colou; "oauth", a autorização dada à aplicação do servidor;
   * "installation", o GitHub App instalado, só na conta de um time.
   */
  auth?: "token" | "oauth" | "installation"
  /** A instalação do GitHub App que a conta usa. */
  installationId?: number
  /** Por que a conta parou; ausente, ela funciona. As três últimas são só da instalação de um App. */
  reconnect?: "refused" | "app_gone" | "restored" | "suspended" | "removed" | "renamed"
  createdAt: string
  updatedAt: string
}

/** Conta de um time. `createdBy` é o nome de quem a cadastrou, só para quem cuida das contas. */
export interface TeamAccount extends Connection {
  createdBy?: string
}

/** De quem é a variável e onde ela vale, da que vence à que cede. */
export type VariableScope = "own_repo" | "own" | "team_repo" | "team"

/** Uma variável num repositório ou de um time; o valor nunca volta. */
export interface Variable {
  id: string
  name: string
  /** "servidor/caminho"; vazio, vale em todos os repositórios. */
  repo: string
  /** Falso, o cofre não confirmou o valor: nenhuma sandbox a recebe até alguém salvar de novo. */
  hasValue: boolean
  createdAt: string
  updatedAt: string
}

export interface TeamVariable extends Variable {
  /** Quem salvou o valor; só para quem cuida das variáveis do time. */
  savedBy?: string
}

export interface TeamVariables {
  items: TeamVariable[]
  limit: number
  /** Se as sandboxes do time as recebem, e quem decidiu. */
  enabled: Setting<boolean>
}

export interface VariableRequest {
  name: string
  value: string
  /** URL ou "servidor/caminho"; só no time pode faltar. */
  repo?: string
}

export interface VariableOrigin {
  scope: VariableScope
  repo?: string
}

export interface SandboxVariable {
  name: string
  from: VariableOrigin
  /** As de mesmo nome que cederam, da mais forte à mais fraca. */
  over: VariableOrigin[]
}

export type OwnVariablesMode = "none" | "named" | "all"

/** Que variáveis do dono as tarefas de um gatilho ou agendamento recebem. */
export interface VariableChoice {
  mode: OwnVariablesMode
  /** Só com "named". */
  names?: string[]
  /** Veio da atualização, com todas, e o dono ainda não a conferiu. Só o servidor a marca. */
  unreviewed?: boolean
}

/** O que a sandbox de uma tarefa recebe das variáveis do dono. */
export interface TaskVariables {
  mode: OwnVariablesMode
  /** A regra de segurança as fecha, seja qual for a escolha. */
  off: boolean
  /** As que o dono liberou só nela; o valor pode ainda não existir. */
  freed: string[]
  /** As que o dono tem, valeriam nela e não chegam. */
  held: string[]
}

export interface SandboxVariables {
  items: SandboxVariable[]
  /** O time tem variáveis para ela, e a regra não as deixa. */
  teamOff: boolean
  /** Sandbox antiga: só recebe as da pessoa que valem em todos os repositórios. */
  outdated: boolean
  /** Só na sandbox de uma tarefa: na que a pessoa abriu, ela recebe todas. */
  task?: TaskVariables | null
}

export interface TeamAccounts {
  /** O que a organização e o time permitem agora. */
  rules: { enabled: boolean; anyRepo: boolean }
  items: TeamAccount[]
}

/**
 * Repositórios em que os agentes podem trabalhar: todos, ou só os de `only`,
 * cada um um repositório ou um grupo ("gitlab.example.com/acme"). Vazia, nenhum.
 */
export interface RepoRule {
  all: boolean
  only: string[]
}

/** Troca uma lista. Se `previous` já não é a que vale, a resposta é 409. */
export interface RepoRuleChange extends RepoRule {
  /** A lista que a pessoa viu antes de mudar. */
  previous: RepoRule
}

/** Quanto pararia com uma lista nova na organização ou no time. */
export interface RepoImpact {
  sandboxes: number
  triggers: number
  schedules: number
}

/** Repositório que o token de uma conta alcança. */
export interface RepoFound {
  /** Servidor/caminho, como nas listas. */
  name: string
  url: string
  /** As listas em vigor o liberam. */
  allowed: boolean
}

export interface RepoSearch {
  term: string
  /** A partir de 1. */
  page: number
  /** Time do recurso que usaria o repositório. */
  teamId?: string
}

export interface RepoResults {
  items: RepoFound[]
  /** Nulo quando não há mais. */
  nextPage: number | null
  /** A instalação do App tem repositórios demais: faltam alguns aqui. */
  more?: boolean
}

/** Servidor de código em que dá para conectar uma conta. */
export interface ConnectionServer {
  provider: ScmProvider
  name: string
  /** Endereço usado quando a pessoa não informa outro. */
  baseUrl: string
}

/** Servidor em que a conta se conecta autorizando a plataforma, sem colar um token. */
export interface AppOption {
  id: string
  provider: ScmProvider
  baseUrl: string
  /** Onde se escolhem os repositórios do GitHub App. */
  installUrl?: string
}

/** Uma aplicação que um time pode usar como robô, e onde a pessoa a alcança. */
export interface AppInstallations extends AppOption {
  /** A pessoa tem a própria conta conectada por ela: é o que prova o que administra. */
  connected: boolean
  installations: { id: number; account: string; suspended: boolean }[]
  /** Por que as instalações desta aplicação não foram lidas; as outras não são afetadas. */
  problem?: string
}

/** Os repositórios de uma instalação que a pessoa administra, como "acme/api". */
export interface AdministeredRepos {
  items: string[]
  /** Há outros além destes. */
  more: boolean
}

/** O GitHub App instalado com que uma conta de time passa a trabalhar. */
export interface InstallationChoice {
  appId: string
  installationId: number
}

/** O que dá para escolher ao conectar uma conta. */
export interface ConnectionOptions {
  items: ConnectionServer[]
  apps: AppOption[]
  /** A organização não aceita token pessoal novo. */
  tokensOff: boolean
}

/** Uma conta nova pela aplicação `appId`, ou outra autorização para `connectionId`, que continua a mesma. */
export type AuthorizationRequest =
  | { connectionId: string }
  | ({ appId: string } & Pick<ConnectionRequest, "name" | "scopes" | "default" | "repositories">)

/** Como terminou uma autorização no servidor de código. */
export interface Authorization {
  /** Em "confirm", a conta passaria a ser de outro usuário. */
  state: "waiting" | "connected" | "confirm" | "failed"
  message?: string
  connection?: Connection
}

/** O que houve com o acesso no servidor ao apagar a conta; em "manual", só a pessoa o revoga. */
export interface Disconnected {
  revocation: "revoked" | "failed" | "manual"
}

/** A aplicação da plataforma num servidor de código. O segredo nunca volta. */
export interface CodeApp extends AppOption {
  clientId: string
  /** O nome do GitHub App no endereço dele. */
  slug?: string
  /** Quantas contas ela autorizou. */
  accounts: number
  /** O cofre tem a chave privada do GitHub App: os times podem usar a instalação dele. */
  hasKey?: boolean
}

export interface CodeApps {
  items: CodeApp[]
  /** O endereço de retorno a cadastrar em cada uma. */
  callbackUrl: string
}

export interface CodeAppInput {
  provider: ScmProvider
  baseUrl?: string
  clientId: string
  clientSecret: string
  slug?: string
  /** O arquivo .pem do GitHub App. */
  privateKey?: string
}

/** Pedido de conexão de uma conta; o que falta fica com o padrão da plataforma. */
export interface ConnectionRequest {
  provider: ScmProvider
  token: string
  name?: string
  baseUrl?: string
  scopes?: string[]
  default?: boolean
  repositories: RepoRule
  /** Põe no time uma conta que alguém já usa como pessoal. */
  confirm?: boolean
}

/** `confirm` aceita que a conta passe a ser de outro usuário ou servidor. */
export type ConnectionPatch = Partial<Omit<ConnectionRequest, "provider" | "repositories">> & {
  repositories?: RepoRuleChange
  confirm?: boolean
}

/** O que usa uma conta, para a pessoa ver antes de apagá-la. */
export interface ConnectionUsage {
  /** `owner` é de quem é cada um, na conta de um time. */
  sandboxes: { id: string; title: string; repoUrl: string; owner?: string }[]
  triggers: { id: string; name: string; repoUrl: string; schedule: boolean; owner?: string }[]
}

/** Qual conta um repositório usaria. */
export interface ConnectionMatch {
  /** Vazio, `reason` diz por quê. */
  connectionId: string
  reason: "" | "not_connected" | "connection_ambiguous" | "repository_not_allowed"
  /** Quem não deixa trabalhar no repositório e quem pode mudar isso; vazio, pode. */
  blocked: string
  /** As contas da pessoa no servidor do repositório e as do time liberadas para ele. */
  candidates: Connection[]
}

/** Passo do agente numa sessão, do diário que o agentd guarda. */
export interface AgentActivity {
  at: string
  session?: string
  kind: "prompt" | "edit" | "command" | "web" | "subagent" | "platform" | "failure" | "done" | "error"
  tool?: string
  detail?: string
  /** Passo de um subagente, e não do agente da sessão. */
  subagent?: boolean
}

/** Commit da branch da sandbox que não está na base. */
export interface WorkspaceCommit {
  hash: string
  at: string
  subject: string
}

/** Arquivo diferente da base, commitado ou não. */
export interface ChangedFile {
  path: string
  oldPath?: string
  status: "added" | "modified" | "deleted" | "renamed" | "untracked"
  added: number
  removed: number
  binary?: boolean
}

/** O que mudou no workspace desde a branch de base. */
export interface WorkspaceChanges {
  /** Falso quando o workspace não é um repositório git. */
  repo: boolean
  branch?: string
  /** O commit do branch no servidor de código. Vazio, ele não o tem; ausente, a sandbox não sabe dizer. */
  sent?: string
  /** O endereço do servidor de `sent`, sem credencial; ausente, não há um só. */
  origin?: string
  /** Branch com que se compara (ex.: origin/main); vazia, só o que não foi commitado. */
  base?: string
  commits: WorkspaceCommit[]
  files: ChangedFile[]
  truncated?: boolean
  /** null: o agente não tem diário, ou a sandbox não o lê. */
  activity: AgentActivity[] | null
  /** O que só existe na sandbox; ausente, não dá para saber. */
  unsent?: Unsent
}

/** Trabalho que nenhum servidor de código tem. */
export interface Unsent {
  commits: number
  files: number
  stashes: number
}

/** Diff de um arquivo, no formato unificado do git. */
export interface FileDiff {
  path: string
  patch: string
  binary?: boolean
  truncated?: boolean
}

/** Onde a pessoa recebe os avisos da plataforma (o webhook nunca volta). */
export interface NotificationSettings {
  googleChat: boolean
}

export type ChatServiceId = "slack" | "google-chat"

/** Um serviço de chat, para quem administra. Nenhum segredo volta. */
export interface ChatChannel {
  service: ChatServiceId
  name: string
  configured: boolean
  enabled: boolean
  app?: string
  /** O que se cadastra no serviço. */
  endpoint: string
  /** Quantas pessoas ligaram a conta. */
  people: number
  receivedAt?: string
  sentAt?: string
  failedAt?: string
  failure?: string
}

/** Um serviço de chat ligado e a conta da pessoa nele. */
export interface ChatAccount {
  service: ChatServiceId
  name: string
  app: string
  linked: boolean
  as?: string
  /** O identificador da conta no serviço: o nome quem escolhe é o dono dela. */
  id?: string
  linkedAt?: string
}

export interface ChatAccounts {
  items: ChatAccount[]
  /** A organização deixa conversar; sem isso, vai só o aviso. */
  content: boolean
}

export interface ChatCode {
  code: string
  expiresAt: string
}

/** Ação da plataforma que depende de uma permissão do token. */
export type TokenPermissionKey = "contents" | "merge_requests" | "issues" | "boards" | "workflows" | "actions"

/** Se o token permite a ação; "unknown" é o que não dá para conferir sem usar. */
export interface TokenPermission {
  key: TokenPermissionKey
  state: "granted" | "missing" | "unknown"
  detail: string
}

/** O que o token conectado permite, conferido ao vivo no servidor de código. */
export interface TokenReport {
  /** Tipo do token, como o servidor o chama: "clássico", "fine-grained", "pessoal". */
  kind: string
  permissions: TokenPermission[]
  /** Quantos repositórios ficaram sem conferir, por serem muitos. */
  unchecked?: number
}

/**
 * O que aciona o agente: comentários com a marca ("mention"), todo comentário da
 * tarefa ("task") ou toda issue e todo comentário ("all").
 */
export type TriggerListen = "mention" | "task" | "all"

/** Gatilho de automação: eventos de um repositório viram tarefas do agente. */
export interface Trigger extends Owned, Permitted {
  id: string
  /** Quem envia os eventos: o servidor do repositório ou uma ferramenta. */
  provider: TriggerSource
  /** Só nos gatilhos de ferramentas. */
  name: string
  /** Vazio quando a ferramenta não está ligada a um repositório. */
  repoUrl: string
  /** Conta de código com que ele age; só vem para o dono. */
  connectionId?: string
  label: string
  blueprint: string
  /** Agente homologado que executa as tarefas; vazio, o do ambiente. */
  agent: string
  /** Sandboxes de reserva já clonadas e preparadas para as tarefas (0 a 2). */
  warm: number
  permissionMode: string
  /** Usuários do servidor que, além do dono, podem acionar. */
  allowedUsers: string[]
  /** O que o agente deve fazer ao receber um evento; vazio usa os passos padrão. */
  instructions: string
  /** O playbook de onde as instruções saíram, na versão em uso; nulo, são soltas. */
  playbook?: TriggerPlaybook | null
  listen: TriggerListen
  /** Marca dos comentários, só com "mention". */
  mention: string
  webhookUrl: string
  /** Por que está parado: uma lista, a conta que sumiu ou ninguém que o comande. Vazio, trabalha. */
  blocked: string
  /** Usuário da conta do time com que ele age; sem ele, é uma do dono. */
  teamAccount?: string
  /** Quem comanda o agente; só vem para o dono. */
  commanders?: string[]
  /** Os liberados que não comandam, por serem contas do time. */
  ignoredUsers?: string[]
  createdAt: string
  /** O que aconteceu com o último evento recebido. */
  lastEvent: string
  lastEventAt: string | null
  /** O quadro que o gatilho acompanha; nulo, nenhum. */
  flow: Flow | null
  /** O que impede o cartão de andar, com o que fazer; vazio, está tudo bem. */
  flowError: string
  /** O revisor de MRs e PRs; nulo, desligado. */
  review?: TriggerReview | null
  /** A correção do CI dos MRs e PRs das tarefas; nula, desligada. */
  fix?: TriggerFix | null
  /** Por quantos dias uma tarefa dele espera na fila. */
  waitDays?: number
  /** O agente publica prints no MR das tarefas; nulo, desligado. */
  prints?: TriggerPrints | null
  /** Que variáveis do dono as tarefas recebem. */
  variablesMode?: OwnVariablesMode
  /** O mesmo, com os nomes; só vem para o dono. */
  variables?: VariableChoice
  /** Só vem na criação e em `getTriggerWebhook`. */
  secret?: string
}

/** As etapas de uma tarefa no quadro, na ordem em que acontecem. */
export type FlowStage = "queue" | "working" | "waiting" | "review" | "done" | "failed"

export interface BoardColumn {
  id: string
  name: string
}

/** O quadro que um gatilho acompanha e a coluna de cada etapa. */
export interface Flow {
  boardId: string
  boardName: string
  boardUrl: string
  stages: Partial<Record<FlowStage, BoardColumn>>
  /** Quem pode mover cartões no quadro também comanda o agente. */
  anyMover: boolean
}

/** Um quadro do repositório, com a coluna de nome parecido para cada etapa. */
export interface BoardChoice {
  id: string
  name: string
  url: string
  columns: BoardColumn[]
  suggested: Partial<Record<FlowStage, string>>
}

export interface FlowRequest {
  boardId: string
  /** O ID da coluna de cada etapa; só a fila é obrigatória. */
  stages: Partial<Record<FlowStage, string>>
  anyMover?: boolean
  /** Começa também as tarefas dos cartões que já estão na fila. */
  startQueued?: boolean
}

/** O que se sabe antes de ligar o acompanhamento. */
export interface FlowCheck {
  /** Impede de ligar. */
  problems: string[]
  warnings: string[]
  /** Quantos cartões já estão na fila. */
  queued: number
  /** O servidor não avisa das mudanças; a plataforma consulta o quadro. */
  polled: boolean
  moversAllowed: boolean
}

/** O revisor de um gatilho. */
export interface TriggerReview {
  /** Revisa de novo a cada push. */
  everyPush: boolean
}

/** A publicação de prints pelo agente. */
export interface TriggerPrints {
  /** Quantos ele publica em cada MR, de 1 a 10. */
  max: number
  /** Quem a pessoa leu que veria as imagens. Se o projeto ficar mais aberto, a opção se desliga. */
  audience: PrintAudience
}

/** A correção do CI de um gatilho. */
export interface TriggerFix {
  /** Quantas vezes o agente tenta em cada MR ou PR, de 1 a 5. */
  attempts: number
}

/** O CI do MR ou PR que a tarefa abriu. */
export interface TaskFix {
  number: number
  url?: string
  /** "working": o agente recebeu a falha. "stopped": parou de vez, e `detail` diz por quê. */
  state: "watching" | "sending" | "working" | "stopped" | "done"
  /** As tentativas gastas, de `limit`. */
  attempts: number
  limit?: number
  detail?: string
  /** Os jobs que falharam na última falha tratada. */
  jobs: { id: string; name: string; step?: string; url?: string }[]
  updatedAt: string
}

/** A última revisão de um MR ou PR. */
export interface CodeReview {
  id: string
  number: number
  title: string
  url: string
  state: "waiting" | "starting" | "running" | "publishing" | "done" | "failed"
  /** Por que espera ou por que falhou. */
  detail?: string
  commit: string
  requestedBy?: string
  comments: number
  updatedAt: string
}

/** Pedido de novo gatilho. */
export interface CreateTriggerRequest {
  /** Ferramenta que envia os eventos; ausente, é o servidor do repositório. */
  source?: ToolSource
  name?: string
  repoUrl: string
  label?: string
  blueprint: string
  agent?: string
  permissionMode?: string
  allowedUsers?: string[]
  instructions?: string
  /** No lugar de `instructions`. */
  playbook?: PlaybookChoice
  listen?: TriggerListen
  mention?: string
  /** Conta de código com que ele age; ausente, a que o repositório usaria. */
  connectionId?: string
  teamId?: string
  review?: TriggerReview
  fix?: TriggerFix
  /** De 1 a 90; ausente, 35. */
  waitDays?: number
  prints?: TriggerPrints
  /** Ausente, nenhuma. */
  variables?: VariableChoice
}

/** Algo de fora ligado ao trabalho de uma sandbox, de qualquer ferramenta. */
export interface WorkLink {
  kind: "issue" | "change" | "alert" | "schedule" | "document" | "link"
  /** gitlab, github, grafana... ou o nome de outra ferramenta. */
  source: string
  /** Como a ferramenta chama: #12, !3, PROJ-45. */
  ref: string
  title: string
  /** Há um título, e só o dono da sandbox o lê. */
  titleHidden?: boolean
  url: string
  /** Só em "change"; vazio quando não se sabe. */
  state: "" | "open" | "merged" | "closed"
  /** Sessão que nasceu do vínculo; vazio vale para a sandbox. */
  session: string
  /** O que abriu a sandbox. */
  origin: boolean
  createdAt: string
}

/** A que a sandbox está ligada e o que já aconteceu nela. */
export interface Work {
  links: WorkLink[]
  /** Mais recentes primeiro. */
  activity: AuditEntry[]
}

/** Tarefa que o agente executa de tempos em tempos. */
export interface ScheduleInput {
  name: string
  /** Vazio quando a tarefa não usa um repositório. */
  repoUrl: string
  blueprint: string
  /** Agente homologado das execuções; vazio, o do ambiente. */
  agent: string
  permissionMode: string
  instructions: string
  /** No lugar de `instructions`; ausente, com as mesmas instruções, nada muda. */
  playbook?: PlaybookChoice
  /** Minuto, hora, dia, mês e dia da semana, no fuso `timeZone`. */
  cron: string
  timeZone: string
  paused: boolean
  /** Conta de código; ausente, segue a atual ou a que o repositório usaria. */
  connectionId?: string
  /** Time que a vê; vazio, só o dono. */
  teamId: string
  /** Variáveis do dono que as execuções recebem; ausente, fica como está, e numa nova, nenhuma. */
  variables?: VariableChoice
}

export interface Schedule extends Omit<ScheduleInput, "teamId">, Owned, Permitted {
  id: string
  /** O playbook na versão em uso. */
  playbookContent?: Playbook
  /** Nulo quando está pausada. */
  nextRunAt: string | null
  /** Por que está parada: uma lista ou a conta que sumiu. Vazio, trabalha. */
  blocked: string
  /** Usuário da conta do time com que ela age; sem ele, é uma do dono. */
  teamAccount?: string
  lastEvent: string
  lastEventAt: string | null
  /** Que variáveis do dono as execuções recebem; os nomes, em `variables`, só vêm para ele. */
  variablesMode?: OwnVariablesMode
}

/** Nota de aprendizado dos agentes, da pessoa ou de um time. */
export interface Memory extends Owned, Permitted {
  id: string
  /** Servidor/grupo/projeto; vazio vale para todos. */
  repo: string
  title: string
  summary: string
  /** Só vem ao abrir a nota. */
  content?: string
  /** A versão atual foi escrita por um agente. */
  byAgent: boolean
  createdAt: string
  updatedAt: string
}

/** Texto de uma nota; o repositório só é escolhido na criação. */
export interface MemoryText {
  title: string
  summary: string
  content: string
}

/** Tarefa autônoma disparada por um evento. */
export interface Task extends Permitted {
  id: string
  sandboxId: string
  session: string
  project: string
  issueIid: number
  issueUrl: string
  title: string
  branch: string
  /**
   * "waiting": espera uma vaga da pessoa ou do time, ou a verba dele; `detail` diz qual. "done": o MR
   * foi aceito. "stopped": a sandbox da tarefa foi apagada. "canceled": saiu da fila sem começar.
   */
  state: "waiting" | "starting" | "running" | "failed" | "stopped" | "canceled" | "done"
  detail?: string
  /** Onde ela está no quadro; ausente, nenhum a acompanha. */
  board?: TaskBoard
  /** O CI do MR ou PR dela; ausente, a plataforma não o acompanha. */
  fix?: TaskFix
  createdAt: string
  updatedAt: string
}

/** Um trabalho que espera para começar. */
export interface QueueItem extends Permitted {
  id: string
  /** "fix" é a correção do CI de um MR ou PR. */
  kind: "task" | "review" | "fix"
  triggerId: string
  /** O nome do gatilho ou do agendamento ou, sem um, o repositório. */
  triggerName: string
  ownerId: string
  ownerName: string
  teamId?: string
  title: string
  /** A issue da tarefa, ou o MR ou PR do resto. */
  number?: number
  url?: string
  /** "check": o servidor de código não respondeu. "restored": voltou de um backup e espera uma pessoa. */
  reason: "limit" | "team_limit" | "team_budget" | "check" | "restored" | "other"
  detail: string
  since: string
  /** Quando ela sai da fila sem começar; só nas tarefas. */
  deadline?: string
  /** O lugar entre as tarefas do mesmo gatilho; só nelas. */
  position?: number
}

export interface TaskBoard {
  stage: FlowStage
  /** Vazia quando a etapa não move o cartão. */
  column?: string
  board: string
  url: string
  /** Alguém levou o cartão para fora do fluxo. */
  paused?: boolean
}

/** Um print do navegador da sandbox. O endereço e o título vêm da página: são só texto. */
export interface BrowserPrint {
  id: string
  sandboxId: string
  session?: string
  url: string
  title?: string
  mediaType: string
  width: number
  height: number
  createdAt: string
  /** Os MRs e PRs em que ele foi publicado, do mais novo ao mais antigo. */
  posts: PrintPost[]
}

export interface PrintPost {
  /** Como o servidor chama o MR: "!12". */
  ref: string
  url: string
  /** O agente publicou sozinho. */
  byAgent: boolean
  createdAt: string
}

/** Quem vê uma imagem enviada ao projeto, do mais fechado ao mais aberto. */
export type PrintAudience = "project" | "internal" | "link" | "public"

/** Onde um print da sandbox pode sair e quem o veria. */
export interface PrintTargets {
  /** "MR" ou "PR". */
  change?: string
  server?: string
  project?: string
  audience?: PrintAudience
  account?: string
  teamAccount?: boolean
  /** Por que não dá para publicar aqui; ausente, dá. */
  unavailable?: string
  targets: { number: number; ref: string; title: string; url: string; branch: string }[]
}

export interface PublishPrintRequest {
  number: number
  alt: string
  /** Quem a pessoa leu que veria a imagem: se mudou, nada sai. */
  audience: PrintAudience
}

/** Tempos (em segundos) e limites ajustados pelo administrador. */
export interface Limits {
  /** 0 desliga a suspensão por inatividade. */
  idleSuspend: number
  doneSuspend: number
  /** 0 nunca apaga. */
  doneKeep: number
  /** Tempo suspensa até ser apagada; 0 nunca apaga. */
  keepSuspended: number
  /** Por quanto tempo o dono mantém uma ligada sem uso; 0 proíbe. */
  keepOnMax: number
  sandboxesPerUser: number
  /** Ligadas ao mesmo tempo; 0 não limita. */
  runningPerUser: number
  /** 0 proíbe fixar. */
  pinnedPerUser: number
  /** Vazio, cada blueprint diz o seu. */
  sizes: SandboxSize[]
  notesPerHour: number
  eventsPerHour: number
  /** Por quanto tempo vale o token de uma sandbox, que ela renova sozinha. */
  agentTokenTTL: number
  /** Por quanto tempo ficam os prints do navegador das sandboxes. */
  printKeep: number
}

/** O que há na instalação agora. */
export interface LimitsUsage {
  running: number
  suspended: number
  /** Suspensas com data para serem apagadas. */
  scheduled: number
  /** Suspensas que a limpeza não apaga, por terem trabalho não enviado ou não se saber. */
  held: number
}

/** O que uma mudança nos limites faria com o que existe hoje. */
export interface LimitsEffect {
  suspended: number
  deleted: number
  /** Concluídas, com tudo enviado, que saem sem aviso no prazo que já valia. */
  silent: number
  held: number
  /** Pessoas com mais sandboxes ligadas do que o novo limite. */
  overRunning: number
  /** Sandboxes que mudariam de recursos ao serem retomadas. */
  resized: number
}

/** Por quantos dias cada registro fica guardado; 0 guarda para sempre. */
export interface Retention {
  auditDays: number
  taskDays: number
  usageDays: number
  /** Muda a cada gravação: quem salva não desfaz a mudança de outra pessoa sem ver. */
  revision: number
}

export interface RetentionView {
  retention: Retention
  defaults: Retention
  auditMinDays: number
  taskMinDays: number
  usageMinDays: number
}

/** Quantos registros sairiam na próxima limpeza. */
export interface RetentionEffect {
  audit: number
  tasks: number
  usage: number
  /** Algum prazo diminui: salvar exige confirmar. */
  shortens: boolean
}

export type AuditExportFormat = "csv" | "jsonl"

/** Client de agente que a plataforma sabe operar; o agente é escolhido na sessão. */
export interface Agent extends AgentInput {
  /** Linha que a plataforma digita na sessão, montada dos argumentos. */
  command: string
  /** Cadastrado pelo administrador; os outros vêm com a plataforma e não mudam. */
  custom: boolean
  updatedBy?: string
  updatedAt?: string
  /** Por que as regras o deixam fora das sandboxes novas; ausente se não deixam. */
  blocked?: string
  /** Homologado pelo administrador: aparece na Nova sessão. */
  enabled: boolean
  /** O das sessões abertas sem escolha, quando o blueprint não define um homologado. */
  default: boolean
  /** Estado da última instalação por imagem própria; ausente sem instalação. */
  build?: AgentBuild
  /** Fim da saída da última instalação (só para o administrador). */
  buildLog?: string
  /** Recebe os servidores MCP do cadastro. */
  mcpServers: boolean
  /** Na entrada de login ("<nome>: entrar"), o agente a que ela pertence; ela acompanha a homologação dele. */
  loginOf?: string
}

/** Estado da instalação de um agente cadastrado. */
export type AgentBuild = "building" | "ready" | "failed"

/** Como a primeira mensagem chega ao agente. */
export type AgentPrompt = "argument" | "option" | "none"

/** O que o administrador informa ao cadastrar um agente. */
export interface AgentInput {
  id: string
  name: string
  /** Executável (só o nome) e opções fixas; a plataforma põe as aspas. */
  args: string[]
  /** Agente conhecido de que herda a integração com a plataforma (um launcher). */
  base?: "" | "claude" | "opencode"
  prompt: AgentPrompt
  /** A opção da primeira mensagem, quando `prompt` é "option". */
  promptFlag?: string
  /** Destinos da internet de que ele precisa, liberados enquanto homologado. */
  hosts: string[]
  /** Variáveis de que ele precisa, que cada pessoa salva em Variáveis. */
  env: string[]
  /** Passos de instalação, no formato do Dockerfile. */
  install?: string
  /** Destinos de que só a instalação precisa: valem só enquanto ela roda. */
  installHosts?: string[]
  /** Comando que autentica a pessoa no agente (mesmo executável); vazio, não há login próprio. */
  login?: string[]
  /** Variável que a plataforma aponta para a pasta de estado do agente, no volume de login da pessoa. */
  stateEnv?: string
}

/** Agentes homologados e o padrão, como o administrador salva. */
export interface AgentSettings {
  enabled: string[]
  default: string
}

/** Destino da internet que as sandboxes podem acessar. */
export interface NetworkHost {
  /** Com ponto inicial (".exemplo.com"), vale também para os subdomínios. */
  host: string
  allowed: boolean
  /** "installation" vem da instalação; "agent", de um agente homologado; "admin" foi liberado na tela. */
  source: "installation" | "agent" | "admin"
  /** O destino recebe arquivos de qualquer pessoa: dados podem sair por ele. */
  acceptsUploads: boolean
  createdBy?: string
  createdAt?: string
}

/** Domínio que o proxy recusou nos últimos dias. */
export interface NetworkBlock {
  host: string
  count: number
  lastAt: string
  /** Nomes dos blueprints em que foi recusado; nunca de quem. */
  blueprints: string[]
}

/** Pedido de um destino para um blueprint ou para um time. */
export interface NetworkRequest {
  id: string
  /** Vazios se o pedido é para um time. */
  blueprintId: string
  blueprint: string
  teamId?: string
  team?: string
  host: string
  /** O nome leva à rede interna, pelo que o proxy recusou. */
  internal?: boolean
  /** Faltam se o pedido é de outra pessoa e quem lê não administra. */
  reason?: string
  requestedBy?: string
  mine: boolean
  status: "pending" | "approved" | "rejected" | "expired"
  acceptsUploads?: boolean
  /** A lista do blueprint não tem o destino: liberar não basta. */
  outsideList?: boolean
  note?: string
  decidedBy?: string
  decidedAt?: string
  createdAt: string
  expiresAt: string
}

/** Destino de fora da organização, liberado só a um blueprint ou a um time. */
export interface NetworkGrant {
  /** Vazios se é de um time. */
  blueprintId: string
  blueprint: string
  teamId?: string
  team?: string
  host: string
  reason: string
  acceptsUploads?: boolean
  outsideList?: boolean
  createdBy: string
  createdAt: string
  /** Falta se não tem prazo. */
  expiresAt?: string
}

/** Prazo de uma aprovação: sem `days`, 90 dias; `forever` é sem prazo. */
export interface NetworkApproval {
  days?: number
  forever?: boolean
  note?: string
}

/** Destino recusado a uma sandbox. */
export interface SandboxBlock {
  host: string
  /**
   * "limit": a sandbox guarda o alcance de antes de trocar de blueprint. "address": está
   * liberado, mas o nome aponta para a rede interna. "wildcard": idem, e liberar o nome completo resolve.
   */
  cause: "organization" | "blueprint" | "limit" | "address" | "wildcard"
  /** O que a pessoa pode fazer. */
  next: "request" | "pending" | "include" | "ask" | "none"
  count: number
  lastAt: string
  acceptsUploads?: boolean
  /** Os times da pessoa que alcançam o destino; a sandbox não é de nenhum deles. */
  teams?: string[]
}

/** Destinos liberados só às sandboxes de um time. */
export interface TeamNetwork {
  hosts: { host: string; acceptsUploads?: boolean; expiresAt?: string }[]
  /** Pedidos à espera, de qualquer pessoa do time. */
  waiting: string[]
}

/** Pede um destino para um blueprint ou para um time, e só um dos dois. */
export interface NewNetworkRequest {
  blueprintId?: string
  teamId?: string
  /** A sandbox em que o destino foi recusado. */
  sandboxId?: string
  host: string
  reason: string
}

/** O que a rede recusou a uma sandbox; só o dono vê. */
export interface SandboxNetwork {
  blueprintId: string
  blueprint: string
  /** O time da sandbox, se ela é de um. */
  teamId?: string
  team?: string
  /** Para quem a pessoa pode pedir um destino. */
  for: ("team" | "blueprint")[]
  blocks: SandboxBlock[]
}

/** Destino da lista de um blueprint. */
export interface ListedHost {
  host: string
  /**
   * "outside": a organização não o libera; fica guardado, sem efeito. "pending": já foi pedido.
   * "team": só as sandboxes dos times em `teams` o alcançam.
   */
  status: "active" | "pending" | "team" | "outside"
  teams?: string[]
  acceptsUploads?: boolean
  /** Liberado só a este blueprint; sem `expiresAt`, sem prazo. */
  granted?: boolean
  expiresAt?: string
}

/** Destinos da internet das sandboxes de um blueprint. */
export interface BlueprintNetwork {
  /** Tem lista própria; sem ela, valem os destinos da organização e `hosts` vem vazio. */
  restricted: boolean
  hosts: ListedHost[]
  /** Vai de volta ao salvar, para não apagar a mudança de outra pessoa. */
  revision: number
  updatedAt?: string
  updatedBy?: string
  /** O que pode deixar de funcionar com esta lista. */
  warnings: string[]
  editable: boolean
  /** Liberados só a este blueprint, estejam ou não na lista. */
  granted: { host: string; expiresAt?: string }[]
  /** Os destinos que a lista pode ter, só para quem edita. */
  available?: string[]
  /** Os que só as sandboxes de um time alcançam, também só para quem edita. */
  teamHosts?: { host: string; team: string }[]
}

/** Tema instalado pela empresa. */
export interface OrgTheme {
  id: string
  name: string
  title: string
  version: string
  productName: string
  active: boolean
  createdAt: string
}

/** Registro da auditoria. */
export interface AuditEntry {
  id: string
  at: string
  actor: string
  action: string
  target: string
  detail?: string
  /** Nome do token de API que agiu no lugar da pessoa. */
  tokenName?: string
  /** O detalhe existe, mas só o dono o lê. */
  detailHidden?: boolean
}

export interface UsageQuery {
  scope: "me" | "team" | "organization"
  teamId?: string
  /** Primeiro e último dia, os dois incluídos, como AAAA-MM-DD. */
  from: string
  to: string
  timeZone: string
}

/** O que foi usado, em segundos. Nunca diz de quem. */
export interface UsageTotals {
  /** Ausente no próprio uso. */
  activePeople?: number
  runSeconds: number
  /** O reservado enquanto ligada: vCPU × s e MB × s. */
  cpuSeconds: number
  memoryMbSeconds: number
  byKind: { person: number; task: number; reserve: number }
  sessions: { total: number; assisted: number; autonomous: number; byAgent: { agent: string; count: number }[] }
  tasks: { total: number; done: number; failed: number; stopped: number; canceled: number; active: number }
  /** Em milionésimos da moeda; só com um preço definido. */
  cost?: number
}

export interface UsageDay {
  date: string
  runSeconds: number
  cpuSeconds: number
  memoryMbSeconds: number
  cost?: number
}

export interface UsageTeam extends UsageTotals {
  kind: "team" | "personal" | "deleted"
  /** Só nos times que ainda existem. */
  teamId?: string
  name?: string
}

export interface UsageReport extends UsageQuery {
  teamName?: string
  measuredSince: string
  /** Há tempo ligado sem os recursos: vCPU·h e GB·h estão incompletos. */
  unknownResources: boolean
  /** A moeda dos custos; ausente sem um preço definido. */
  currency?: string
  totals: UsageTotals
  /** Só no próprio uso e no da organização. */
  days?: UsageDay[]
  /** Só no da organização. */
  teams?: UsageTeam[]
}

/** O preço do recurso reservado, um só para a organização, em milionésimos da moeda. */
export interface UsagePrice {
  /** Texto livre, como aparece nas telas. */
  currency: string
  cpuHour: number
  gbHour: number
  /** O fuso em que o mês começa. */
  timeZone: string
}

/** O mês de um time e o limite de ligadas. Sem preço, não há moeda nem gasto; sem orçamento, não há `amount`. */
export interface TeamBudget {
  teamId: string
  teamName: string
  /** AAAA-MM. */
  month?: string
  currency?: string
  amount?: number
  spent?: number
  /** Atingido o orçamento, novas sandboxes esperam o mês seguinte. */
  block?: boolean
  /** Quantas sandboxes o time pode ter ligadas ao mesmo tempo; ausente, sem limite. */
  running?: number
  /** Quantas estão ligadas agora. */
  on: number
  /** Parte do tempo não tem os recursos registrados: o gasto real é maior. */
  unknownResources?: boolean
}

/** O que mudar no time; o que falta fica como está. */
export interface TeamBudgetChange {
  amount?: number
  block?: boolean
  /** Zero tira o limite. */
  running?: number
}

export interface Budgets {
  price?: UsagePrice
  teams: TeamBudget[]
}

/** Vazio sem um preço definido. */
export interface SandboxCost {
  cost?: number
  currency?: string
  /** O custo é só o dos últimos dias, porque o uso mais antigo foi apagado. */
  keptDays?: number
  /** Parte do tempo não tem os recursos registrados: o custo real é maior. */
  unknownResources?: boolean
}

/** Um token de API. O valor só vem na criação; `hint` são os 4 últimos caracteres. */
export interface ApiToken {
  id: string
  ownerId: string
  owner: string
  ownerEmail: string
  name: string
  scopes: string[]
  hint: string
  createdAt: string
  /** Já considera a validade máxima da organização. */
  expiresAt: string
  lastUsedAt?: string
  expired: boolean
  /** Parado até o dono entrar de novo na plataforma. */
  needsLogin: boolean
}

export interface CreatedApiToken extends ApiToken {
  secret: string
}

export interface ApiTokenRequest {
  name: string
  scopes: string[]
  expiresInDays: number
}

/** Regras da organização para os tokens de API. */
export interface ApiTokenPolicy {
  enabled: boolean
  maxDays: number
  /** De quantos em quantos dias quem entra por um provedor precisa entrar; 0 não exige. */
  loginDays: number
}

/** De quem são os eventos que um webhook recebe. */
export type WebhookScope = "personal" | "team" | "organization"

/** Um webhook de saída, como a pessoa o vê. */
export interface Webhook {
  id: string
  name: string
  scope: WebhookScope
  ownerId: string
  owner: string
  teamId?: string
  /** Só vem para quem o edita: pode trazer uma credencial. */
  url?: string
  host: string
  events: string[]
  /** `failed`: a plataforma o desligou por falhas; `gone`: o destino pediu para parar. */
  state: "active" | "paused" | "failed" | "gone"
  /** Desde quando nenhuma entrega dá certo. */
  failingSince?: string
  lastDeliveredAt?: string
  createdAt: string
  /** O período em que faltam registros da auditoria no destino; sem `until`, a cópia está parada. */
  auditGap?: { since: string; until?: string }
  /** Por que um webhook ligado não recebe nada. */
  blocked?: "policy" | "host" | "access" | "team"
  can: string[]
}

export interface CreatedWebhook extends Webhook {
  secret: string
}

export interface WebhookRequest {
  name: string
  url: string
  scope: WebhookScope
  teamId?: string
  events: string[]
  /** Sem ele, nasce ligado. */
  state?: "active" | "paused"
}

export interface WebhookPatch {
  name?: string
  url?: string
  events?: string[]
  state?: "active" | "paused"
}

/** Uma entrega do histórico, com o corpo enviado. */
export interface WebhookDelivery {
  id: string
  eventId: string
  type: string
  status: "pending" | "delivered" | "failed" | "discarded"
  /** Um teste ou um reenvio, pedido na tela. */
  manual: boolean
  attempts: number
  lastAttemptAt?: string
  statusCode?: number
  durationMs?: number
  error?: "address" | "no_answer" | "tls" | "rejected" | "platform"
  nextAttemptAt?: string
  body?: string
  createdAt: string
}

/** Regras da organização para os webhooks. */
export interface WebhookPolicy {
  enabled: boolean
  /** Destinos aceitos; vazia, qualquer um da internet. `.example.com` inclui os subdomínios. */
  hosts: string[]
}

/** Pedido de merge request (ou pull request, no GitHub) a partir de uma sandbox. */
export interface MergeRequestRequest {
  sourceBranch: string
  targetBranch: string
  title: string
  description: string
}

/** Resultado do envio de um anexo: caminho do arquivo dentro da sandbox. */
export interface UploadResult {
  path: string
}

/** De quem é um perfil; na ordem em que valem. */
export type ProfileLevel = "organization" | "team" | "person"

/** Um campo a preencher, citado no texto como {{key}}. */
export interface PlaybookField {
  key: string
  label: string
  type: "text" | "choice"
  options?: string[]
  required: boolean
  initial?: string
}

/** Um pedido pronto, que alguém escolhe fazer. As sugestões não dão permissão a nada. */
export interface Playbook {
  name: string
  description: string
  text: string
  fields: PlaybookField[]
  repoUrl?: string
  blueprint?: string
  agent?: string
}

/** A parte do evento que um campo recebe. */
export type EventSource = "title" | "body" | "url"

/** Um playbook preso a uma versão, com o que entra em cada campo. */
export interface PlaybookChoice {
  id: string
  version: number
  values: Record<string, string>
  event: Record<string, EventSource>
}

export interface TriggerPlaybook extends PlaybookChoice {
  content: Playbook
}

/** Um playbook que a pessoa pode escolher. */
export interface UsablePlaybook extends Omit<ProfileItem, "authorName" | "files" | "playbook"> {
  playbook: Playbook
}

/** O que roda sozinho com um playbook. */
export interface PlaybookUses {
  uses: { id: string; name: string; repoUrl: string; schedule: boolean; version: number }[]
  /** Quantos mais, que a pessoa não pode ver. */
  others: number
}

/** Instruções, skill ou playbook de um perfil, na versão em vigor. */
export interface ProfileItem {
  id: string
  level: ProfileLevel
  teamId?: string
  kind: "instructions" | "skill" | "playbook"
  name: string
  description: string
  enabled: boolean
  /** As pessoas não podem dispensá-la. */
  required: boolean
  /** Traz script ou comando que roda sozinho. */
  commands: boolean
  version: number
  hash: string
  size: number
  authorId: string
  authorName: string
  savedAt: string
  /** Conteúdo por caminho; as listas de skills não o trazem. */
  files?: Record<string, string>
  /** O conteúdo de um playbook, que vem no lugar de `files`. */
  playbook?: Playbook
  /** Quantas vezes um playbook foi usado; de quem, não se guarda. */
  uses?: number
}

export type ProfileVersion = Pick<
  ProfileItem,
  "version" | "name" | "hash" | "size" | "commands" | "authorId" | "authorName" | "savedAt"
>

/** O que um time restringe das regras da organização. */
export interface TeamProfilePolicy {
  personalSkills: boolean
  commands: boolean
  personalPlaybooks: boolean
  /** Servidores MCP de cada pessoa. */
  personalMcp: boolean
  /** Servidores MCP em que cada pessoa entra com a própria conta. */
  mcpLogins: boolean
}

/** Regras da organização para os perfis. */
export interface ProfilePolicy extends TeamProfilePolicy {
  maxFileKb: number
  maxFiles: number
  maxSkills: number
  maxPlaybooks: number
  maxLevelKb: number
  /** Servidores MCP por perfil. */
  maxMcpServers: number
  /** Tamanho da resposta e demora de cada pedido a um servidor MCP. */
  maxMcpKb: number
  mcpSeconds: number
}

/** Por que um servidor ligado não chega às sandboxes. */
export type McpBlocked = "policy" | "network" | "secret" | "name" | "team" | "logins" | "issuer"

/** Por que um servidor não respondeu ao teste; o que ele disse nunca vem. */
export type McpReason =
  | "network"
  | "address"
  | "no_answer"
  | "tls"
  | "denied"
  | "rejected"
  | "protocol"
  | "too_big"
  | "scope"
  | "login_unreachable"
  | "login_none"
  | "login_resource"
  | "login_metadata"
  | "login_pkce"
  | "login_origin"
  | "login_client"
  | "login_changed"

/** De onde vem a credencial: do cadastro ou do login de cada pessoa. */
export type McpAuth = "headers" | "oauth"

/** A conexão da pessoa a um servidor MCP. O token nunca sai da plataforma. */
export interface McpLogin {
  state: "none" | "connected" | "expired" | "reconnect"
  /** Por que autorizar de novo. */
  reason?: "refused" | "client" | "unsaved"
  scopes: string[]
  /** Permissões que faltaram num uso: conectar de novo pede também. */
  wanted: string[]
  /** As tarefas sem ninguém por perto também a usam. */
  unattended: boolean
  since?: string
}

/** Uma conexão na lista da pessoa, também a um servidor que ela não recebe mais. */
export interface OwnMcpLogin extends McpLogin {
  serverId: string
  server: string
  level: ProfileLevel
  teamId?: string
  url: string
  issuer: string
  /** Não é usada agora: o servidor está desligado ou não chega mais à pessoa. */
  idle: boolean
}

/** Onde se faz o login num servidor, para quem cuida dele conferir. */
export interface McpLoginFound {
  issuer: string
  /** O endereço em que cada pessoa vai autorizar. */
  host: string
  /** Para o que o acesso vale, se for mais que este servidor. */
  resource?: string
  scopes: string[]
  /** Como a plataforma se cadastra; `none` pede um client informado à mão, e `other`, um deste login. */
  client: "given" | "document" | "automatic" | "none" | "other"
  callbackUrl: string
  approved: boolean
}

/** Uma autorização começada: mostre `host` antes de abrir `url`. */
export interface McpLoginStarted {
  url: string
  host: string
  issuer: string
  scopes: string[]
}

/** O que restou no servidor de login depois de desfazer a conexão. */
export interface McpDisconnected {
  revocation: "revoked" | "failed" | "manual"
  issuer: string
}

export interface McpAuthorization {
  state: "waiting" | "connected" | "failed"
  message?: string
  server: string
  level: ProfileLevel
  teamId?: string
}

/** Servidor MCP de um perfil. O valor dos cabeçalhos fica no cofre. */
export interface McpServer {
  id: string
  level: ProfileLevel
  teamId?: string
  name: string
  description: string
  url: string
  auth: McpAuth
  /** Só os nomes. */
  headers: string[]
  /** As permissões a pedir no login; vazia, as que o servidor disser. */
  scopes: string[]
  /** A plataforma no servidor de login, se alguém a cadastrou lá à mão. */
  clientId?: string
  /** O client tem um segredo, mesmo que o cofre o tenha perdido. */
  hasSecret: boolean
  /** O servidor de login aprovado. */
  issuer?: string
  /** O endereço da página de login aprovada. */
  loginHost?: string
  /** Para o que o acesso vale, se for mais que este servidor. */
  loginResource?: string
  /** O servidor de login recusa o client informado: só quem cuida resolve. */
  loginProblem?: "client"
  /** As permitidas; vazia, todas. */
  tools: string[]
  enabled: boolean
  /** As tarefas sem ninguém por perto também o recebem. */
  unattended: boolean
  /** A credencial está guardada. */
  ready: boolean
  /** Ferramentas novas ou diferentes desde o último teste. */
  changed: string[]
  /** Sobe a cada mudança salva. */
  version: number
  /** Só para quem cuida dele. */
  savedBy?: string
  blocked?: McpBlocked
  /** A conexão de quem pede, num servidor com o login de cada pessoa. */
  login?: McpLogin
  /** O endereço de retorno a cadastrar num client informado à mão; só para quem cuida dele. */
  callbackUrl?: string
  createdAt: string
  updatedAt: string
}

export interface McpServerRequest extends Pick<
  McpServer,
  "name" | "description" | "url" | "auth" | "scopes" | "clientId" | "tools" | "enabled" | "unattended"
> {
  /** Sem valor, fica o que já estava guardado. */
  headers: { name: string; value?: string }[]
  /** Sem valor, fica o que já estava guardado. */
  clientSecret?: string
}

/** A mudança a partir da versão que a pessoa leu: se já há outra, a resposta é 409. */
export interface McpServerChange extends McpServerRequest {
  version: number
}

export interface McpServerList {
  items: McpServer[]
  canEdit: boolean
  /** Vale também para quem deixou de operar agentes, nos próprios. */
  canDelete: boolean
  limit: number
  /** Falso no perfil pessoal se as regras não aceitam servidores pessoais. */
  allowed: boolean
  /** As regras aceitam servidores com o login de cada pessoa. */
  logins: boolean
}

export interface McpTool {
  name: string
  description: string
  allowed: boolean
  changed: boolean
}

export interface McpReport {
  tools: McpTool[]
  reason?: McpReason
  login?: McpLoginFound
}

export interface Profile {
  level: ProfileLevel
  teamId?: string
  canEdit: boolean
  instructions: ProfileItem | null
  skills: ProfileItem[]
  playbooks: ProfileItem[]
  /** Skills deste perfil que a pessoa dispensou. */
  dismissed: string[]
  /** Regras que valem aqui, já com a escolha do time. */
  policy: ProfilePolicy
  size: number
}

/** O que acontece com uma skill numa sandbox. */
export type SkillState = "active" | "disabled" | "dismissed" | "blocked" | "hidden"

export interface ComposedSkill extends Omit<ProfileItem, "authorName"> {
  state: SkillState
  /** A de mesmo nome que vale no lugar desta. */
  hiddenBy?: string
}

/** O que o agente de uma sandbox nova receberia. */
export interface ProfilePreview {
  instructions: Omit<ProfileItem, "authorName">[]
  skills: ComposedSkill[]
  mcpServers: Pick<McpServer, "id" | "level" | "name" | "description" | "blocked">[]
  /** O texto inteiro, como o agente o lê. */
  context: string
}

export interface ProfileLayer {
  level: ProfileLevel
  kind: ProfileItem["kind"] | "mcp"
  itemId: string
  name: string
  version: number
  hash: string
}

/** O perfil em vigor numa sandbox. */
export interface SandboxProfile {
  applied: boolean
  appliedAt?: string
  hash: string
  layers: ProfileLayer[]
  /** O perfil mudou desde que a sandbox o recebeu. */
  outdated: boolean
  /** Há servidores MCP para ela, mas o programa dela é de antes deles. */
  noMcp: boolean
  error: string
}

/** Trecho de uma lista que cresce sem limite. */
export interface Page<T> {
  items: T[]
  /** Nulo na última página. */
  nextCursor: string | null
}

export type TriggerPatch = Partial<
  Pick<
    Trigger,
    | "allowedUsers"
    | "instructions"
    | "listen"
    | "mention"
    | "agent"
    | "warm"
    | "connectionId"
    | "waitDays"
    | "variables"
  >
> & {
  playbook?: PlaybookChoice
  review?: TriggerReview
  /** Desliga o revisor. */
  reviewOff?: true
  fix?: TriggerFix
  /** Desliga a correção do CI. */
  fixOff?: true
  prints?: TriggerPrints
  /** Desliga a publicação de prints. */
  printsOff?: true
}

/** Contrato de dados da plataforma usado pela interface. */
export interface PlatformApi {
  me(): Promise<Me>
  logout(): Promise<{ logoutUrl: string }>
  getLoginOptions(): Promise<LoginOptions>
  /** Entra com senha; `newPassword` é exigida no primeiro acesso. */
  loginWithPassword(email: string, password: string, newPassword?: string): Promise<void>
  /** Depois da senha certa, quando a organização exige o segundo fator que a conta não tem. */
  startLoginFactor(): Promise<NewFactor>
  /** Termina o login com o código; os de recuperação só vêm se ele acabou de ser ligado. */
  finishLogin(code: string): Promise<RecoveryCodesIssued>
  getSecondFactor(): Promise<SecondFactor>
  /** Pede uma chave para ligar ou trocar; `code` é do fator atual, se houver. */
  startSecondFactor(password: string, code: string): Promise<NewFactor>
  confirmSecondFactor(code: string, revokeTokens: boolean): Promise<RecoveryCodesIssued>
  /** Os de antes deixam de valer. */
  renewRecoveryCodes(password: string, code: string): Promise<RecoveryCodesIssued>
  disableSecondFactor(password: string, code: string): Promise<void>
  /** Troca a própria senha e encerra as outras sessões abertas; `revokeTokens` apaga também os tokens de API e desliga as contas de chat. */
  changePassword(current: string, next: string, revokeTokens?: boolean): Promise<void>
  /** Só consulta: perguntar não conta como uso. */
  getLoginTime(): Promise<LoginTime>
  /** Diz que a pessoa está usando a interface. */
  touchLogin(): Promise<LoginTime>
  getAgentLogins(): Promise<AgentLogins>
  /** `account` é a conta que a pessoa viu: se já é outra, a API recusa. */
  confirmAgentLogin(agent: string, account: string): Promise<void>
  /** Apaga o login guardado; a pessoa entra de novo na próxima sandbox. */
  eraseAgentLogin(agent: string, account: string): Promise<void>
  listLoginPlaces(): Promise<LoginPlace[]>
  endLoginPlace(id: string): Promise<void>
  /** Sai de todos os navegadores ou, com `others`, de todos menos deste. */
  endLoginPlaces(others: boolean): Promise<{ logoutUrl: string }>
  getLimits(): Promise<{ limits: Limits; defaults: Limits; usage: LimitsUsage }>
  /** O efeito de salvar estes valores; não muda nada. */
  previewLimits(limits: Limits): Promise<LimitsEffect>
  /** O que vale para um time; sem ele, para o que é pessoal. */
  getPolicy(teamId?: string): Promise<Policy>
  /** Quantas sandboxes têm Docker, e continuam com ele se for proibido. */
  countDockerSandboxes(teamId?: string): Promise<number>
  /** Os editores no navegador abertos, que acabam se a regra os proibir. */
  countWebEditors(teamId?: string): Promise<WebEditorUse>
  setLimits(limits: Limits): Promise<void>
  /** Volta aos padrões da instalação. */
  resetLimits(): Promise<void>
  listAgents(): Promise<Agent[]>
  setAgents(settings: AgentSettings): Promise<void>
  /** Volta aos da instalação: todos homologados, Claude Code como padrão. */
  resetAgents(): Promise<void>
  /** Cadastra um agente, que nasce fora da homologação. */
  createAgent(agent: AgentInput): Promise<Agent>
  updateAgent(id: string, agent: AgentInput): Promise<Agent>
  /** Apaga um agente cadastrado; o padrão não sai. */
  deleteAgent(id: string): Promise<void>
  listNetworkHosts(): Promise<NetworkHost[]>
  /** Libera o destino (aceita URL e *.dominio) ou religa um da instalação. */
  allowNetworkHost(host: string): Promise<NetworkHost>
  /** Remove o liberado na tela ou desliga um da instalação. */
  removeNetworkHost(host: string): Promise<void>
  listNetworkBlocks(): Promise<NetworkBlock[]>
  /** "failing": o proxy não reconhece as sandboxes, e não há listas por blueprint. */
  getNetworkIdentity(): Promise<{ state: "unknown" | "ok" | "failing"; checkedAt?: string }>
  /** Todos, para quem administra; os próprios, para as outras pessoas. */
  listNetworkRequests(): Promise<NetworkRequest[]>
  /** Se o destino já foi pedido, devolve o pedido que existe. */
  requestNetworkHost(req: NewNetworkRequest): Promise<NetworkRequest>
  withdrawNetworkRequest(id: string): Promise<void>
  approveNetworkRequest(id: string, approval: NetworkApproval): Promise<NetworkRequest>
  rejectNetworkRequest(id: string, note: string): Promise<NetworkRequest>
  listNetworkGrants(): Promise<NetworkGrant[]>
  revokeNetworkGrant(blueprintId: string, host: string): Promise<void>
  getTeamNetwork(teamId: string): Promise<TeamNetwork>
  /** Encerra a liberação de um time; só quem administra. */
  revokeTeamHost(teamId: string, host: string): Promise<void>
  getSandboxNetwork(sandboxId: string): Promise<SandboxNetwork>
  getAccess(): Promise<Access>
  setLocalLogin(enabled: boolean): Promise<void>
  /** Sem ID, cria o provedor. */
  saveLoginProvider(id: string | null, req: LoginProviderInput): Promise<LoginProvider>
  deleteLoginProvider(id: string): Promise<void>
  /** `provider` é o ID do provedor ou `SSO_PROVIDER`. */
  getLoginGroups(provider: string): Promise<LoginGroups>
  setLoginGroups(provider: string, groups: LoginGroupsInput): Promise<LoginGroups>
  /** `provider` é o ID do provedor ou `SSO_PROVIDER`. */
  getDirectory(provider: string): Promise<Directory>
  setDirectory(provider: string, req: DirectoryInput): Promise<Directory>
  /** O valor só aparece nesta resposta. Zero dias não vence. */
  createDirectoryToken(provider: string, expiresInDays: number): Promise<DirectoryToken & { secret: string }>
  revokeDirectoryToken(provider: string, id: string): Promise<void>
  /** A senha inicial só aparece nesta resposta. */
  createPerson(req: { email: string; name: string; role: Role }): Promise<{ person: Person; password: string }>
  setPersonAccess(id: string, access: { role: Role; disabled: boolean }): Promise<void>
  resetPersonPassword(id: string): Promise<{ password: string }>
  /** Para quem perdeu o celular e os códigos de recuperação. */
  resetPersonSecondFactor(id: string): Promise<void>
  /** Tira a pessoa de todos os navegadores e diz de quantos. */
  endPersonLogins(id: string): Promise<{ ended: number }>
  listApiTokens(): Promise<ApiToken[]>
  /** Os de todas as pessoas, para quem administra. */
  listAllApiTokens(): Promise<ApiToken[]>
  createApiToken(req: ApiTokenRequest): Promise<CreatedApiToken>
  revokeApiToken(id: string): Promise<void>
  getApiTokenPolicy(): Promise<ApiTokenPolicy>
  setApiTokenPolicy(policy: ApiTokenPolicy): Promise<void>
  /** Os webhooks que a pessoa alcança: os dela e os que ela administra. */
  listWebhooks(): Promise<Webhook[]>
  createWebhook(req: WebhookRequest): Promise<CreatedWebhook>
  updateWebhook(id: string, patch: WebhookPatch): Promise<Webhook>
  deleteWebhook(id: string): Promise<void>
  /** Troca o segredo; o antigo ainda assina por 24 horas. */
  rotateWebhookSecret(id: string): Promise<{ secret: string }>
  pingWebhook(id: string): Promise<void>
  listWebhookDeliveries(id: string, cursor?: string): Promise<Page<WebhookDelivery>>
  resendWebhookDelivery(id: string, deliveryId: string): Promise<void>
  getWebhookPolicy(): Promise<WebhookPolicy>
  setWebhookPolicy(policy: WebhookPolicy): Promise<void>
  getOrganization(): Promise<Organization>
  setOrganization(organization: Organization): Promise<Organization>
  /** As regras de segurança da organização, para guardar ou levar a outra instalação. */
  exportPolicy(): Promise<PolicyDocument>
  comparePolicy(source: PolicySource): Promise<PolicyComparison>
  applyPolicy(source: PolicySource, revision: string): Promise<PolicyComparison>
  /** Repositórios que a organização libera; só o administrador. */
  getOrganizationRepos(): Promise<RepoRule>
  setOrganizationRepos(change: RepoRuleChange): Promise<RepoRule>
  getOrganizationReposImpact(rule: RepoRule): Promise<RepoImpact>
  /** Os que o time libera; valem junto com os da organização. */
  getTeamRepos(teamId: string): Promise<RepoRule>
  setTeamRepos(teamId: string, change: RepoRuleChange): Promise<RepoRule>
  getTeamReposImpact(teamId: string, rule: RepoRule): Promise<RepoImpact>
  /** Os times da pessoa; para o administrador, todos. */
  listTeams(): Promise<Team[]>
  createTeam(name: string): Promise<Team>
  updateTeam(id: string, team: Pick<Team, "name" | "policy" | "revision">): Promise<Team>
  /** Os recursos do time voltam a ser só dos donos. */
  deleteTeam(id: string): Promise<void>
  listTeamMembers(teamId: string): Promise<TeamMember[]>
  /** Inclui quem já entrou na plataforma, pelo e-mail. */
  addTeamMember(teamId: string, email: string, role: TeamRole): Promise<TeamMember>
  setTeamMember(teamId: string, userId: string, role: TeamRole): Promise<TeamMember>
  removeTeamMember(teamId: string, userId: string): Promise<void>
  listBlueprints(): Promise<Blueprint[]>
  listSandboxes(): Promise<SandboxInfo[]>
  /** Copia o workspace da sandbox para um blueprint novo; sem time, visível a todos. */
  saveBlueprint(sandboxId: string, req: { name: string; description: string; teamId?: string }): Promise<Blueprint>
  deleteBlueprint(id: string): Promise<void>
  getBlueprintNetwork(id: string): Promise<BlueprintNetwork>
  setBlueprintNetwork(id: string, list: { hosts: string[]; revision: number }): Promise<BlueprintNetwork>
  /** Volta aos destinos da organização. */
  clearBlueprintNetwork(id: string, revision: number): Promise<void>
  getBlueprint(id: string): Promise<BlueprintDetail>
  /** Salva uma versão; com Dockerfile, a imagem é construída em seguida. */
  updateBlueprint(id: string, req: UpdateBlueprintRequest): Promise<{ version: BlueprintVersion; warnings: string[] }>
  duplicateBlueprint(id: string): Promise<Blueprint>
  /** Apaga as versões editadas e volta ao original. */
  restoreBlueprint(id: string): Promise<void>
  getUpkeep(blueprintId: string): Promise<BlueprintUpkeep>
  setUpkeep(blueprintId: string, req: BlueprintUpkeepRequest): Promise<BlueprintUpkeep>
  /** Mede o workspace salvo, para quem edita; a primeira vez pode demorar. */
  getSavedWorkspace(blueprintId: string): Promise<SavedWorkspace>
  /** As últimas rodadas, da mais nova para a mais antiga, sem a saída. */
  listRuns(blueprintId: string): Promise<BlueprintRun[]>
  getRun(blueprintId: string, runId: string): Promise<BlueprintRun>
  /** `testRepo` é o repositório do teste que a pessoa viu; exigido se outra o escolheu. */
  startRun(blueprintId: string, kind: BlueprintRun["kind"], testRepo?: string): Promise<BlueprintRun>
  cancelRun(blueprintId: string, runId: string): Promise<void>
  /** As falhas da imagem de uma versão, das mais graves para as menos. */
  listImageFindings(blueprintId: string, version: number): Promise<ImageFinding[]>
  /** Pede para verificar de novo a imagem de uma versão. */
  scanBlueprint(id: string, version: number): Promise<void>
  /** Com as vencidas e as revogadas. */
  listImageExceptions(): Promise<ImageException[]>
  createImageException(req: ImageExceptionRequest): Promise<ImageException>
  revokeImageException(id: string): Promise<void>
  getImageSecurity(): Promise<ImageSecurity>
  /** Com `leaked`, a chave anterior deixa de valer na hora. */
  rotateSigningKey(leaked: boolean): Promise<{ key: string; refused: number }>
  getImageCleanup(): Promise<ImageCleanup>
  setImageCleanup(settings: CleanupSettings): Promise<ImageCleanup>
  /** Apaga agora uma imagem da lista; recusa se algo voltou a usá-la. */
  deleteImageLeftover(ref: string): Promise<void>
  /** Pede para parar o registry do cluster e recuperar o disco. */
  compactRegistry(): Promise<void>
  /** Propostas dos agentes nas sandboxes do usuário. */
  listProposals(): Promise<BlueprintProposal[]>
  /** Cria o blueprint proposto com o workspace atual da sandbox. */
  /** `testRepo` como em `updateBlueprint`, se a proposta muda um blueprint. */
  approveProposal(id: string, testRepo?: string): Promise<Blueprint>
  rejectProposal(id: string): Promise<void>
  createSandbox(req: CreateSandboxRequest): Promise<SandboxInfo>
  suspendSandbox(id: string): Promise<SandboxInfo>
  resumeSandbox(id: string): Promise<SandboxInfo>
  deleteSandbox(id: string): Promise<void>
  /** Abre uma sessão; sem `agent`, vale o do blueprint, se homologado, ou o padrão. */
  createSession(sandboxId: string, name?: string, agent?: string, options?: SessionOptions): Promise<{ name: string }>
  killSession(sandboxId: string, name: string): Promise<void>
  /** `session` é onde o arquivo foi anexado: só com ela quem o dono deixar o vê. */
  uploadAttachment(sandboxId: string, file: File, session: string): Promise<UploadResult>
  listConnections(): Promise<Connection[]>
  getConnectionOptions(): Promise<ConnectionOptions>
  /** Começa uma autorização e devolve a página do servidor de código a abrir. */
  startAuthorization(req: AuthorizationRequest): Promise<{ url: string }>
  getAuthorization(id: string): Promise<Authorization>
  /** Aceita que a conta passe a ser do usuário que autorizou. */
  confirmAuthorization(id: string): Promise<Authorization>
  cancelAuthorization(id: string): Promise<void>
  listCodeApps(): Promise<CodeApps>
  createCodeApp(req: CodeAppInput): Promise<CodeApp>
  updateCodeApp(
    id: string,
    patch: Partial<Pick<CodeAppInput, "clientSecret" | "slug" | "privateKey">>
  ): Promise<CodeApp>
  deleteCodeApp(id: string): Promise<void>
  /** Contas de um time. Nas operações seguintes, `teamId` diz que a conta é dele. */
  listTeamAccounts(teamId: string): Promise<TeamAccounts>
  listTeamInstallations(teamId: string): Promise<{ items: AppInstallations[] }>
  listInstallationRepositories(teamId: string, choice: InstallationChoice): Promise<AdministeredRepos>
  /** Cadastra no time a conta do GitHub App instalado. */
  installTeamAccount(
    teamId: string,
    req: InstallationChoice & Pick<ConnectionRequest, "name" | "scopes" | "default" | "repositories">
  ): Promise<Connection>
  /** Passa a conta do time para o App instalado, ou confirma a instalação de uma que parou. */
  reinstallTeamAccount(
    teamId: string,
    id: string,
    req: InstallationChoice & { repositories: RepoRuleChange; confirm?: boolean }
  ): Promise<Connection>
  createConnection(req: ConnectionRequest, teamId?: string): Promise<Connection>
  updateConnection(id: string, patch: ConnectionPatch, teamId?: string): Promise<Connection>
  /** A conta de um time não diz o que houve no servidor: o token é dele. */
  deleteConnection(id: string, teamId?: string): Promise<Disconnected | undefined>
  /** Confere ao vivo o que o token da conta permite. */
  getConnectionPermissions(id: string, teamId?: string): Promise<TokenReport>
  getConnectionUsage(id: string, teamId?: string): Promise<ConnectionUsage>
  /** O que usa a conta e perderia o repositório com esta lista. */
  getConnectionImpact(id: string, rule: RepoRule, teamId?: string): Promise<ConnectionUsage>
  /** Procura no servidor, com o token da conta; só o dono. */
  searchRepositories(connectionId: string, search: RepoSearch, accountTeamId?: string): Promise<RepoResults>
  /**
   * `unattended` é um gatilho ou agendamento: num novo, a conta do time vem antes
   * da pessoal. Com `existing`, ela não entra sozinha.
   */
  matchConnection(
    repoUrl: string,
    use?: { teamId?: string; connectionId?: string; unattended?: boolean; existing?: boolean }
  ): Promise<ConnectionMatch>
  getNotifications(): Promise<NotificationSettings>
  /** Liga os avisos no espaço do webhook; a plataforma manda uma mensagem de boas-vindas antes de guardar. */
  connectGoogleChat(url: string): Promise<void>
  disconnectGoogleChat(): Promise<void>
  /** Só para quem administra. */
  listChatChannels(): Promise<ChatChannel[]>
  /** Os segredos são conferidos no serviço antes de guardados; o que faltar fica como estava. */
  setChatChannel(service: ChatServiceId, req: { enabled: boolean; secrets?: Record<string, string> }): Promise<void>
  testChatChannel(service: ChatServiceId): Promise<void>
  deleteChatChannel(service: ChatServiceId): Promise<void>
  listChatAccounts(): Promise<ChatAccounts>
  /** O código que a pessoa manda ao app; cancela o anterior. */
  createChatCode(service: ChatServiceId): Promise<ChatCode>
  unlinkChatAccount(service: ChatServiceId): Promise<void>
  listSecrets(): Promise<string[]>
  putSecret(name: string, value: string): Promise<void>
  deleteSecret(name: string): Promise<void>
  /** Variáveis da pessoa que valem num repositório só. */
  listVariables(): Promise<{ items: Variable[]; limit: number }>
  putVariable(req: VariableRequest): Promise<Variable>
  deleteVariable(id: string): Promise<void>
  listTeamVariables(teamId: string): Promise<TeamVariables>
  putTeamVariable(teamId: string, req: VariableRequest): Promise<TeamVariable>
  deleteTeamVariable(teamId: string, id: string): Promise<void>
  /** De onde vem cada variável da sandbox; só a dona. */
  getSandboxVariables(sandboxId: string): Promise<SandboxVariables>
  /** Libera para a sandbox de uma tarefa uma variável da pessoa, ou desfaz. */
  freeSandboxVariable(sandboxId: string, name: string): Promise<void>
  holdSandboxVariable(sandboxId: string, name: string): Promise<void>
  listTriggers(): Promise<Trigger[]>
  createTrigger(req: CreateTriggerRequest): Promise<Trigger>
  /** URL e segredo para configurar o webhook; só o dono consulta. */
  getTriggerWebhook(id: string): Promise<Trigger>
  /** Muda só os campos enviados. */
  updateTrigger(id: string, patch: TriggerPatch): Promise<Trigger>
  deleteTrigger(id: string): Promise<void>
  /** As últimas revisões de código do gatilho. */
  listReviews(triggerId: string): Promise<CodeReview[]>
  /** Os quadros do repositório, lidos agora com a conta do dono. */
  listBoards(triggerId: string): Promise<BoardChoice[]>
  checkFlow(triggerId: string, req: FlowRequest): Promise<FlowCheck>
  setFlow(triggerId: string, req: FlowRequest): Promise<Trigger>
  clearFlow(triggerId: string): Promise<Trigger>
  listSchedules(): Promise<Schedule[]>
  /** Sem ID, cria a tarefa agendada. */
  saveSchedule(id: string | null, req: ScheduleInput): Promise<Schedule>
  /** Executa agora, sem mexer na próxima execução. */
  runSchedule(id: string): Promise<void>
  deleteSchedule(id: string): Promise<void>
  /** Notas sem o conteúdo, e se os agentes usam a memória. */
  listMemories(): Promise<{ enabled: boolean; items: Memory[] }>
  setMemoryEnabled(enabled: boolean): Promise<void>
  getMemory(id: string): Promise<Memory>
  createMemory(req: MemoryText & { repoUrl?: string; teamId?: string }): Promise<Memory>
  updateMemory(id: string, req: MemoryText): Promise<Memory>
  deleteMemory(id: string): Promise<void>
  /** `level` é "me", "organization" ou o id de um time. */
  getProfile(level: string): Promise<Profile>
  /** Texto vazio apaga as instruções; `version` é a que se editava. */
  saveInstructions(level: string, text: string, version: number): Promise<void>
  createSkill(level: string, files: Record<string, string>): Promise<ProfileItem>
  /** Lê um .zip ou .tar.gz e devolve os arquivos, sem gravar. */
  importSkill(level: string, file: File): Promise<Record<string, string>>
  getProfileItem(id: string, version?: number): Promise<ProfileItem>
  /** Os playbooks que a pessoa pode usar: os dela, os dos times e os da organização. */
  listPlaybooks(): Promise<UsablePlaybook[]>
  listPlaybookExamples(): Promise<Playbook[]>
  createPlaybook(level: string, playbook: Playbook): Promise<ProfileItem>
  updatePlaybook(id: string, playbook: Playbook, version: number): Promise<ProfileItem>
  /** O pedido pronto, sem enviar nada. */
  renderPlaybook(id: string, req: { version: number; values: Record<string, string>; teamId: string }): Promise<string>
  getPlaybookUses(id: string): Promise<PlaybookUses>
  updateSkill(id: string, files: Record<string, string>, version: number): Promise<ProfileItem>
  setSkillState(id: string, state: { enabled: boolean; required: boolean }): Promise<ProfileItem>
  deleteProfileItem(id: string): Promise<void>
  listProfileVersions(id: string): Promise<ProfileVersion[]>
  /** A versão guardada vira a mais nova. */
  restoreProfileItem(id: string, version: number): Promise<ProfileItem>
  /** Dispensa, só para a pessoa, uma skill do time ou da organização. */
  dismissSkill(id: string, dismissed: boolean): Promise<void>
  previewProfile(teamId: string, blueprint: string): Promise<ProfilePreview>
  getProfilePolicy(): Promise<ProfilePolicy>
  setProfilePolicy(policy: ProfilePolicy): Promise<void>
  getTeamProfilePolicy(teamId: string): Promise<TeamProfilePolicy>
  setTeamProfilePolicy(teamId: string, policy: TeamProfilePolicy): Promise<void>
  listMcpServers(level: string): Promise<McpServerList>
  createMcpServer(level: string, req: McpServerRequest): Promise<McpServer>
  updateMcpServer(id: string, req: McpServerChange): Promise<McpServer>
  deleteMcpServer(id: string): Promise<void>
  /** Pergunta ao servidor que ferramentas ele tem. */
  testMcpServer(id: string): Promise<McpReport>
  /** Aprova o endereço de login que o teste mostrou. */
  /** `read` é o que o teste mostrou. */
  approveMcpIssuer(id: string, read: Pick<McpLoginFound, "issuer" | "host" | "resource">): Promise<McpServer>
  /** Começa a conectar a pessoa; ela autoriza na página do servidor de login. */
  connectMcp(id: string): Promise<McpLoginStarted>
  setMcpLoginTasks(id: string, unattended: boolean): Promise<McpLogin>
  disconnectMcp(id: string): Promise<McpDisconnected>
  listMcpLogins(): Promise<OwnMcpLogin[]>
  getMcpAuthorization(id: string): Promise<McpAuthorization>
  getSandboxProfile(sandboxId: string): Promise<SandboxProfile>
  /** Aplica o perfil de agora; vale para as sessões abertas depois. */
  applySandboxProfile(sandboxId: string): Promise<SandboxProfile>
  /** Mais recentes primeiro; sem cursor, começa do início. */
  listTasks(cursor?: string): Promise<Page<Task>>
  /** O que espera para começar nos gatilhos que a pessoa pode parar. */
  listQueue(): Promise<QueueItem[]>
  /** Tira da fila uma tarefa que ainda não começou. */
  cancelTask(id: string): Promise<void>
  /** Todas as de um gatilho; devolve quantas saíram. */
  cancelQueue(triggerId: string): Promise<{ count: number }>
  /** Deixa começar uma tarefa que voltou de um backup. */
  confirmTask(id: string): Promise<void>
  confirmQueue(triggerId: string): Promise<{ count: number }>
  /** Vazio devolve a escolha do título ao agente. */
  renameSandbox(id: string, title: string): Promise<void>
  keepSandbox(id: string, change: SandboxKeeping): Promise<void>
  /** Troca a conta de código que a sandbox usa; só o dono. */
  setSandboxConnection(id: string, connectionId: string): Promise<void>
  getWork(sandboxId: string): Promise<Work>
  /** O que mudou no workspace: commits, arquivos e o diário do agente (sandbox ligada). */
  getChanges(sandboxId: string): Promise<WorkspaceChanges>
  getFileDiff(sandboxId: string, path: string): Promise<FileDiff>
  /** Os prints que o agente tirou no navegador, do mais novo ao mais antigo; só o dono. */
  listPrints(sandboxId: string): Promise<BrowserPrint[]>
  /** Endereço da imagem de um print, para mostrar e baixar. */
  printUrl(print: BrowserPrint): string
  /** Endereço da miniatura, para a lista. */
  printThumbUrl(print: BrowserPrint): string
  deletePrint(print: BrowserPrint): Promise<void>
  /** Quem veria os prints que o agente publicasse nas tarefas do gatilho. */
  getTriggerPrintAudience(triggerId: string): Promise<{ audience: PrintAudience }>
  /** O mesmo, antes de criar o gatilho. */
  getPrintAudience(req: {
    repoUrl: string
    teamId?: string
    connectionId?: string
  }): Promise<{ audience: PrintAudience }>
  /** Os MRs e PRs abertos em que um print da sandbox pode sair. */
  getPrintTargets(sandboxId: string): Promise<PrintTargets>
  publishPrint(print: BrowserPrint, req: PublishPrintRequest): Promise<PrintPost>
  /** Nome do produto definido pelo tema ativo; vazio usa o padrão. */
  getProductName(): Promise<string>
  listThemes(): Promise<OrgTheme[]>
  /** Instala sem ativar; `ignored` traz as variáveis que a plataforma não usa. */
  installTheme(manifest: string): Promise<{ theme: OrgTheme; ignored: string[] }>
  /** Ativa para todos; null volta ao tema padrão. */
  activateTheme(id: string | null): Promise<void>
  deleteTheme(id: string): Promise<void>
  /** Endereço do CSS do tema ativo (null) ou de um tema específico, para prévia. */
  themeCssUrl(id: string | null): string
  listAudit(cursor?: string): Promise<Page<AuditEntry>>
  /** As ações de `from` até antes de `before`, da mais antiga para a mais nova. */
  exportAudit(query: { format: AuditExportFormat; from: string; before: string }): Promise<Blob>
  getRetention(): Promise<RetentionView>
  /** O que os prazos apagariam; não muda nada. */
  previewRetention(next: Retention): Promise<RetentionEffect>
  /** Um prazo menor é recusado sem `confirm`. */
  setRetention(next: Retention, confirm: boolean): Promise<void>
  getUsage(query: UsageQuery): Promise<UsageReport>
  /** O mesmo em CSV, uma linha por time. */
  exportUsage(query: UsageQuery): Promise<Blob>
  /** O preço e o orçamento de cada time no mês. */
  getBudgets(): Promise<Budgets>
  /** Recusa com "currency_change" se a moeda muda e há orçamentos, até alguém confirmar. */
  setUsagePrice(price: UsagePrice, confirmCurrency: boolean): Promise<void>
  /** Os orçamentos ficam guardados. */
  deleteUsagePrice(): Promise<void>
  getTeamBudget(teamId: string): Promise<TeamBudget>
  setTeamBudget(teamId: string, change: TeamBudgetChange): Promise<void>
  /** Tira o orçamento e o bloqueio; o limite de ligadas fica. */
  deleteTeamBudget(teamId: string): Promise<void>
  /** Só para quem é dono da sandbox. */
  getSandboxCost(sandboxId: string): Promise<SandboxCost>
  createMergeRequest(sandboxId: string, req: MergeRequestRequest): Promise<{ iid: number; webUrl: string }>
  /** Só para quem é dono da sandbox. */
  getSessionShares(sandboxId: string, session: string): Promise<SessionShares>
  getSessionRecording(sandboxId: string, session: string): Promise<SessionRecording>
  /** Quem acompanha a sessão é avisado antes de a gravação começar. */
  startRecording(sandboxId: string, session: string): Promise<Recording>
  stopRecording(sandboxId: string, session: string): Promise<void>
  /** As da própria pessoa, da mais nova para a mais antiga. */
  listRecordings(): Promise<Recording[]>
  /** O conteúdo, em asciicast v2. Fica na auditoria. */
  getRecordingContent(id: string): Promise<string>
  recordingDownloadUrl(recording: Recording): string
  deleteRecording(id: string): Promise<void>
  /** Quanto ocupam as de todos, para quem administra. */
  listStoredRecordings(): Promise<StoredRecording[]>
  /** Quem já tem convite fica com o prazo e o nível novos. */
  shareSession(sandboxId: string, session: string, req: ShareRequest): Promise<SessionShare[]>
  setShareAccess(sandboxId: string, session: string, access: ShareAccess): Promise<void>
  stopSharing(sandboxId: string, session: string): Promise<void>
  stopShare(sandboxId: string, shareId: string): Promise<void>
  /** Dá o controle da sessão a quem a acompanha, ou troca o prazo, a contar de agora. */
  giveControl(sandboxId: string, shareId: string, seconds: number): Promise<SessionControl>
  takeControl(sandboxId: string, shareId: string): Promise<void>
  /** Devolve o controle recebido por um convite. */
  returnControl(shareId: string): Promise<void>
  listSharedSessions(): Promise<SharedSession[]>
  /** As mudanças da sandbox de outra pessoa, sem o diário do agente. */
  getSharedChanges(shareId: string): Promise<WorkspaceChanges>
  getSharedFileDiff(shareId: string, path: string): Promise<FileDiff>
  listSharedAttachments(shareId: string): Promise<SharedAttachment[]>
  /** O link é desta pessoa, e serve uma vez. */
  openSharedPreview(shareId: string): Promise<{ url: string }>
  downloadSharedAttachment(shareId: string, id: string, signal: AbortSignal): Promise<Blob>
  /** Só para quem é dono da sandbox. */
  getHandoff(sandboxId: string): Promise<HandoffOverview>
  offerHandoff(sandboxId: string, req: HandoffRequest): Promise<HandoffOffer>
  cancelHandoff(sandboxId: string): Promise<void>
  /** As tarefas divididas da pessoa, da mais nova à mais antiga. */
  listSplits(): Promise<Split[]>
  getSplit(id: string): Promise<Split>
  splitRoom(parts: number, separate: boolean): Promise<SplitRoom>
  createSplit(req: SplitRequest): Promise<Split>
  confirmSplit(id: string, req: SplitRequest): Promise<Split>
  continueSplit(id: string): Promise<void>
  cancelSplit(id: string): Promise<void>
  separateSplit(id: string): Promise<Split>
  deleteSplit(id: string): Promise<void>
  movePart(id: string, part: string, action: PartAction): Promise<void>
  /** Os trabalhos que esperam a resposta da pessoa. */
  listHandoffs(): Promise<ReceivedHandoff[]>
  acceptHandoff(id: string, req: HandoffAcceptance): Promise<SandboxInfo>
  refuseHandoff(id: string): Promise<void>
  /** null se a sandbox não veio de outra pessoa. */
  getSandboxBrief(sandboxId: string): Promise<SandboxBrief | null>
  /** O pedido que a primeira sessão ainda não usou; nulo, não há. */
  getSandboxPrompt(sandboxId: string): Promise<SandboxPrompt | null>
  /** Escreve uma sugestão numa sessão de outra pessoa. */
  suggest(shareId: string, text: string): Promise<Suggestion>
  /** As sugestões de quem pede, com as respostas das últimas 24 horas. */
  listSuggestions(shareId: string): Promise<Suggestion[]>
  withdrawSuggestion(shareId: string, id: string): Promise<void>
  /** Só o dono da sandbox. O agente recebe o texto se estiver parado. */
  acceptSuggestion(sandboxId: string, id: string, req: SuggestionAcceptance): Promise<Suggestion>
  refuseSuggestion(sandboxId: string, id: string): Promise<void>
  /** Os editores ligados à sandbox (só o dono), e o que as regras deixam. */
  getSandboxEditors(sandboxId: string): Promise<SandboxEditors>
  /** O código que liga um editor. Vale uma vez, por 5 minutos, e substitui o anterior. */
  createEditorCode(sandboxId: string): Promise<EditorCode>
  /** Encerra um acesso; as conexões dele caem na hora. */
  endEditor(sandboxId: string, id: string): Promise<void>
  /** O ra-editor que esta instalação oferece, com a soma de cada arquivo; vazio, nenhum. */
  listEditorDownloads(): Promise<EditorDownload[]>
  /** O editor no navegador da sandbox (só o dono). */
  getWebEditor(sandboxId: string): Promise<SandboxWebEditor>
  /** Abre o editor em segundo plano, ou devolve o que já está aberto. */
  openWebEditor(sandboxId: string): Promise<WebEditor>
  endWebEditor(sandboxId: string): Promise<void>
  /** Link de um minuto que abre a porta da sandbox no navegador (só o dono). */
  openPreview(sandboxId: string, port: number): Promise<{ url: string }>
}

/** Uma sandbox que ocupa uma vaga. */
export interface BusySandbox {
  id: string
  title?: string
  /** O dono, só nas de outra pessoa. */
  ownerName?: string
}

/** Erro devolvido pela API, com código estável para a interface decidir o que mostrar. */
/** O pedido guardado ao criar a sandbox. */
export interface SandboxPrompt {
  text: string
  /** O agente que o playbook sugeriu. */
  agent?: string
}

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  /** Em "running_limit" e "team_running_limit", as ligadas que a pessoa pode suspender para abrir a vaga. */
  readonly sandboxes: BusySandbox[]

  constructor(status: number, code: string, message: string, sandboxes: BusySandbox[] = []) {
    super(message)
    this.sandboxes = sandboxes
    this.name = "ApiError"
    this.status = status
    this.code = code
  }
}

/** Indica se o erro significa "precisa fazer login". */
export function isUnauthenticated(err: unknown): boolean {
  return err instanceof ApiError && err.status === 401
}
