import type { BlockFrom, Level } from "./api/types"
import { formatDuration } from "./duration"

/** Uma regra de segurança como a comparação de um perfil ou arquivo a mostra. */
export interface PolicyRule {
  label: string
  value: (value: never) => string
  /** O que acontece, quando ela fecha, com o que já está ligado ou compartilhado. */
  closing?: string
}

const allowed = (on: boolean) => (on ? "Permitido" : "Proibido")
const onOff = (on: boolean) => (on ? "Sim" : "Não")
const count = (n: number) => String(n)
const kb = (n: number) => `${n} KB`
const days = (n: number) => formatDuration(n * 86400)

export const LEVEL_NAMES: Record<Level, string> = {
  off: "Desligado",
  tasks: "Só nas tarefas",
  all: "Em todas as sandboxes",
}
export const BLOCK_NAMES: Record<BlockFrom, string> = {
  never: "Só avisar",
  critical: "Críticas",
  high: "Altas ou críticas",
  medium: "Médias ou mais graves",
}
const level = (value: Level) => LEVEL_NAMES[value]

const NEXT_PUSH = "Vale a partir do próximo push."
const NEXT_REVIEW = "Vale a partir da próxima revisão."
const NEXT_IMAGE = "As imagens em uso continuam. Uma falha conhecida depois só impede uma semana mais tarde."
const NEXT_SAVE = "O que já existe fica guardado."

/** Pelo nome na API. Uma regra do perfil Padrão que falte aqui reprova os testes. */
export const POLICY_RULES: Record<string, PolicyRule> = {
  "git.protectDefault": { label: "Proteger o branch padrão", value: level, closing: NEXT_PUSH },
  "git.protected": {
    label: "Outros branches protegidos",
    value: (names: string[]) => names.join(", ") || "Nenhum",
    closing: NEXT_PUSH,
  },
  "git.pushOptions": { label: "Recusar as opções do git push", value: level, closing: NEXT_PUSH },
  "sandbox.docker": {
    label: "Docker",
    value: allowed,
    closing: "As sandboxes que já o têm continuam com ele, também ao retomar. As de reserva são apagadas.",
  },
  "sandbox.preview": { label: "Preview", value: allowed, closing: "As abas abertas param em até 30 segundos." },
  "sandbox.browser": {
    label: "Navegador do agente",
    value: allowed,
    closing: "Para na hora, também nas sandboxes abertas.",
  },
  "review.enabled": {
    label: "Revisor de código",
    value: allowed,
    closing: "Vale também para as revisões na fila. Os gatilhos guardam a configuração.",
  },
  "review.forkLogin": { label: "Login do agente em forks", value: allowed, closing: NEXT_REVIEW },
  "review.maxDiffKB": { label: "Maior mudança revisada", value: kb, closing: NEXT_REVIEW },
  "review.maxMinutes": {
    label: "Tempo de cada revisão",
    value: (n: number) => formatDuration(n * 60),
    closing: NEXT_REVIEW,
  },
  "review.maxComments": { label: "Comentários por revisão", value: count, closing: NEXT_REVIEW },
  "blueprints.blockFrom": {
    label: "Impedir versões com falhas",
    value: (from: BlockFrom) => BLOCK_NAMES[from],
    closing: NEXT_IMAGE,
  },
  "blueprints.unfixed": {
    label: "Contar falhas sem correção",
    value: (on: boolean) => (on ? "Contam" : "Não contam"),
    closing: NEXT_IMAGE,
  },
  "blueprints.unverified": {
    label: "Imagens não verificadas",
    value: (on: boolean) => (on ? "Impedir" : "Só avisar"),
    closing: "Sem a base de falhas em dia, nenhuma versão nova passa a valer. As imagens em uso continuam.",
  },
  maintainersEdit: {
    label: "Maintainers agem no que é dos colegas",
    value: allowed,
    closing: "Vale na hora. O que eles já puseram para rodar continua.",
  },
  teamAccounts: {
    label: "Contas de código do time",
    value: allowed,
    closing:
      "Continuam cadastradas, mas param: os gatilhos e agendamentos que as usam param também, e as tarefas em curso perdem o acesso ao repositório.",
  },
  teamAccountsAnyRepo: {
    label: "Conta de time em qualquer repositório",
    value: allowed,
    closing: "As que estavam em todos param até alguém escolher os repositórios.",
  },
  boardMovers: {
    label: "Quem move cartões no quadro comanda o agente",
    value: allowed,
    closing: "Vale a partir do próximo movimento.",
  },
  "sharing.watch": {
    label: "Convidar para acompanhar uma sessão",
    value: allowed,
    closing: "Os convites em vigor acabam na hora, também para quem está vendo agora.",
  },
  "sharing.suggest": {
    label: "Aceitar sugestões de quem acompanha",
    value: allowed,
    closing: "Os convites em vigor continuam, só para ver.",
  },
  "sharing.drive": {
    label: "Dar o controle de uma sessão",
    value: allowed,
    closing: "Quem está no controle o perde na hora. O que essa pessoa deixou rodando continua.",
  },
  "sharing.driveSeconds": {
    label: "Maior prazo do controle",
    value: formatDuration,
    closing: "Vale para o próximo controle dado.",
  },
  "sharing.handoff": {
    label: "Passar o trabalho adiante",
    value: allowed,
    closing: "As ofertas sem resposta acabam na hora. O que já foi aceito fica com quem aceitou.",
  },
  "sharing.outsideTeam": {
    label: "Convidar quem é de fora do time",
    value: allowed,
    closing: "Os convites e as ofertas a quem é de fora acabam na hora.",
  },
  "sharing.maxSeconds": {
    label: "Maior prazo de um convite",
    value: formatDuration,
    closing: "Os convites em vigor que passam do novo prazo são encurtados.",
  },
  noWebhooks: {
    label: "Webhooks levam o que é dos times",
    value: (closed: boolean) => allowed(!closed),
    closing: "Vale a partir da próxima entrega. Os webhooks continuam cadastrados.",
  },
  "apiTokens.enabled": {
    label: "Tokens de API",
    value: allowed,
    closing: "Todos param na hora, sem ser apagados: voltam a valer se a regra for reaberta.",
  },
  "apiTokens.maxDays": {
    label: "Maior validade de um token",
    value: days,
    closing: "Vale também para os que já existem, desde a criação deles.",
  },
  "apiTokens.loginDays": {
    label: "Entrar de novo para o token valer",
    value: (n: number) => (n === 0 ? "Não exige" : `A cada ${days(n)}`),
    closing: "Vale também para os tokens que já existem.",
  },
  "profiles.personalSkills": {
    label: "Skills pessoais",
    value: allowed,
    closing: "Saem das próximas entregas às sandboxes, sem ser apagadas.",
  },
  "profiles.commands": {
    label: "Skills com scripts e comandos",
    value: allowed,
    closing: "Saem das próximas entregas às sandboxes, sem ser apagadas.",
  },
  "profiles.maxFileKb": { label: "Tamanho de cada arquivo de skill", value: kb, closing: NEXT_SAVE },
  "profiles.maxFiles": { label: "Arquivos por skill", value: count, closing: NEXT_SAVE },
  "profiles.maxSkills": { label: "Skills por perfil", value: count, closing: NEXT_SAVE },
  "profiles.maxLevelKb": { label: "Tamanho de cada perfil", value: kb, closing: NEXT_SAVE },
  "authorship.commit": { label: "Identificar o agente nos commits", value: onOff },
  "authorship.mergeRequest": { label: "Identificar o agente nos MRs e PRs", value: onOff },
  "authorship.comment": { label: "Identificar o agente nos comentários", value: onOff },
  "authorship.sessionLink": { label: "Pôr o endereço da sessão no git", value: onOff },
  "authorship.label": { label: "Label dos MRs do agente", value: (name: string) => name || "Nenhuma" },
  "authorship.teamsChange": { label: "Times mudam a identificação do agente", value: allowed },
}

/** Uma regra que esta interface ainda não conhece aparece pelo nome, e não some. */
export function describeRule(rule: string): PolicyRule {
  return POLICY_RULES[rule] ?? { label: rule, value: (value: unknown) => JSON.stringify(value) }
}
