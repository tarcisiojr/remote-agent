import type { BlockFrom, Level, SecondFactorRule, WebEditorMissing, WebEditorUse } from "./api/types"
import { DAY, formatDuration } from "./duration"
import { formatMemory } from "./lifecycle"

/** Uma regra de segurança como a comparação de um perfil ou arquivo a mostra. */
export interface PolicyRule {
  label: string
  value: (value: never) => string
  /** O que acontece, quando ela fecha, com o que já está ligado ou compartilhado. */
  closing?: string
  /** O que passa a poder acontecer quando ela abre: é o risco que a pessoa lê antes de confirmar. */
  opening?: string | ((to: never, from: never) => string)
  /** O efeito da que não abre nem fecha. */
  changing?: string
}

const allowed = (on: boolean) => (on ? "Permitido" : "Proibido")
const onOff = (on: boolean) => (on ? "Sim" : "Não")
const count = (n: number) => String(n)
const NEXT_PART = "Vale para as partes que ainda não começaram. As que já trabalham seguem."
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
export const SECOND_FACTOR_NAMES: Record<SecondFactorRule, string> = {
  optional: "Opcional",
  admins: "Obrigatório para administradores",
  everyone: "Obrigatório para todos",
}
const level = (value: Level) => LEVEL_NAMES[value]

const NEXT_PUSH = "Vale a partir do próximo push."
const NEXT_REVIEW = "Vale a partir da próxima revisão."
const NEXT_LOOK = "Vale a partir da próxima falha do CI."
const REFUSED = "são recusadas na hora, também por gatilho e agendamento. As que já existem continuam."
const NEXT_IMAGE = `Sandboxes novas de um blueprint cuja imagem não passa na regra ${REFUSED}`
/** Continuar conectado não conta como entrar. */
const TOKENS_COUNT_LOGINS =
  "Os tokens de API e a conversa pelo chat de quem usa um provedor contam os dias desde a última entrada, e podem parar com a pessoa ainda conectada."
const NEXT_SAVE = "O que já existe fica guardado."

const protectDefaultRisk = (to: Level) =>
  to === "off"
    ? "Os agentes poderão publicar direto no branch padrão, sem revisão, também nas tarefas. Uma issue mal-intencionada pode levar código ao que vai para produção."
    : "Nas sandboxes que as pessoas abrem, os agentes poderão publicar direto no branch padrão, sem revisão. As tarefas continuam impedidas."
const pushOptionsRisk = (to: Level) =>
  `${to === "off" ? "Também nas tarefas" : "Nas sandboxes que as pessoas abrem"}, o agente poderá abrir um MR por fora da plataforma: pronto para merge e sem dizer que foi ele. Onde há branch protegido, continua recusado.`
const protectedRisk = (to: string[], from: string[]) =>
  `Os agentes poderão publicar direto em ${from.filter((name) => !to.includes(name)).join(", ")}, sem revisão, se outra regra não o proteger.`
const blockFromRisk = (to: BlockFrom) =>
  to === "never"
    ? "Versões com falhas conhecidas, até as críticas, valerão com um aviso. O que as pessoas abrirem delas roda com a conta e os segredos de cada uma."
    : `Só as falhas da faixa “${BLOCK_NAMES[to].toLowerCase()}” impedirão uma versão. As mais leves viram aviso.`

/** Zero não limita. */
export const idleLimit = (seconds: number) => (seconds === 0 ? "Sem limite" : `Até ${formatDuration(seconds)}`)

/** Pelo nome na API. Uma regra do perfil Padrão que falte aqui reprova os testes. */
export const POLICY_RULES: Record<string, PolicyRule> = {
  "git.protectDefault": {
    label: "Proteger o branch padrão",
    value: level,
    closing: NEXT_PUSH,
    opening: protectDefaultRisk,
  },
  "git.protected": {
    label: "Outros branches protegidos",
    value: (names: string[]) => names.join(", ") || "Nenhum",
    closing: NEXT_PUSH,
    opening: protectedRisk,
  },
  "git.pushOptions": {
    label: "Recusar as opções do git push",
    value: level,
    closing: NEXT_PUSH,
    opening: pushOptionsRisk,
  },
  "sandbox.docker": {
    label: "Docker",
    value: allowed,
    closing:
      "As sandboxes que já o têm continuam com ele, também ao retomar. As novas de blueprints que o usam são recusadas, também por gatilho e agendamento.",
    opening: "As sandboxes novas poderão rodar containers, isolados na microVM de cada uma.",
  },
  "sandbox.preview": {
    label: "Preview",
    value: allowed,
    closing: "As abas abertas param em até 30 segundos.",
    opening: "Quem é dono de uma sandbox poderá abrir no navegador o que o agente publicar numa porta dela.",
  },
  "sandbox.browser": {
    label: "Navegador do agente",
    value: allowed,
    closing:
      "Para na hora, também nas sandboxes abertas. As novas de blueprints que o ligam são recusadas, também por gatilho e agendamento.",
    opening: "Nos blueprints que o ligam, o agente poderá abrir páginas num navegador dentro da sandbox.",
  },
  "sandbox.publishPrints": {
    label: "Prints publicados pelo agente",
    value: allowed,
    closing:
      "O agente não publica mais nenhum, também nas tarefas em curso. Os que já estão nos MRs continuam lá, e os gatilhos guardam a configuração.",
    opening:
      "Quem edita um gatilho poderá deixar o agente publicar prints no MR sem ninguém olhar antes. Uma imagem pode mostrar senha, token ou dado de alguém, nenhum filtro garante o contrário, e num repositório público qualquer pessoa a vê.",
  },
  "sandbox.confirmLogin": {
    label: "Conta do login dos agentes",
    value: (on: boolean) => (on ? "Perguntar" : "Não conferir"),
    closing:
      "Vale para a próxima sandbox que ligar. Se o login de um agente mudou de conta, ela não liga até a pessoa dizer se foi ela, e as tarefas sem ninguém olhando terminam com o aviso.",
    opening:
      "Um agente enganado pode trocar o login da pessoa pelo de outra conta, e o trabalho dela passa a ir para lá sem ninguém perguntar.",
  },
  "sandbox.editor": {
    label: "Editor na máquina da pessoa",
    value: allowed,
    closing: "Os editores ligados caem na hora, e ninguém liga outro. O que já foi salvo continua na sandbox.",
    opening:
      "Quem é dono de uma sandbox poderá abri-la no VS Code, no Zed ou em outro editor da própria máquina, com um terminal dentro dela, e copiar os arquivos para fora. O que ela alcança na rede não muda.",
  },
  "sandbox.editorSeconds": {
    label: "Duração do acesso pelo editor",
    value: formatDuration,
    closing: "Vale também para os editores já ligados. Os que passaram do novo prazo caem na hora.",
    opening:
      "Uma máquina esquecida aberta, ou copiada, terá acesso à sandbox por mais tempo. Os editores já ligados ficam com o prazo que tinham.",
  },
  "sandbox.webEditor": {
    label: "Editor no navegador",
    value: allowed,
    closing:
      "Os editores abertos são encerrados na hora, e ninguém abre outro. O que já foi salvo continua no workspace.",
    opening:
      "Quem é dono de uma sandbox poderá editar o código dela numa aba do navegador e enviar os commits, com as mesmas regras de branch. Cada editor é um ambiente a mais, com memória própria, sem os segredos nem os logins da sandbox. O código do projeto executa nele, sai pela mesma rede e alcança o git do repositório da sandbox.",
  },
  "sandbox.webEditorSeconds": {
    label: "Duração do editor no navegador",
    value: formatDuration,
    closing: "Vale também para os editores já abertos. Os que passaram do novo prazo são encerrados na hora.",
    opening: "Cada editor poderá ficar aberto por mais tempo, ocupando memória. Os já abertos ficam com o prazo deles.",
  },
  "sandbox.webEditorMemoryMb": {
    label: "Memória do editor no navegador",
    value: formatMemory,
    closing: "Vale para os próximos editores. Com pouca memória, completar código em projetos grandes pode falhar.",
    opening: "Cada editor aberto reservará mais memória nas máquinas da instalação.",
  },
  "sandbox.teamVariables": {
    label: "Variáveis de time",
    value: allowed,
    closing:
      "As sessões novas abrem sem elas; as já abertas continuam com os valores até terminar. Ninguém guarda outra, e as que existem podem ser removidas.",
    opening:
      "As sandboxes de cada time voltam a receber as variáveis guardadas nele. O agente e quem conduz a sessão conseguem ler os valores.",
  },
  "sandbox.taskVariables": {
    label: "Variáveis da pessoa nas tarefas",
    value: allowed,
    closing:
      "As tarefas de gatilhos e agendamentos deixam de receber as variáveis da pessoa, nas sessões novas, mesmo as que ela já escolheu ou liberou. As do time seguem a regra delas.",
    opening:
      "Os gatilhos e agendamentos voltam a entregar as variáveis que o dono de cada um escolheu, e as que ele liberou. Quem escreve a issue influencia o que o agente faz com elas.",
  },
  "login.maxSeconds": {
    label: "Validade do login no navegador",
    value: formatDuration,
    closing:
      "Vale também para quem já entrou: um login mais antigo que o novo prazo acaba em até 30 segundos. O que roda nas sandboxes continua.",
    opening: (to: number) =>
      "Um navegador esquecido aberto, ou um cookie copiado, dará acesso por mais tempo. Quem sair da empresa, ou perder o papel no provedor de login, continuará com o de antes até entrar de novo ou ser bloqueado." +
      (to >= DAY ? ` ${TOKENS_COUNT_LOGINS}` : ""),
  },
  "login.idleSeconds": {
    label: "Login sem uso",
    value: idleLimit,
    closing:
      "Vale também para quem já entrou: um login parado há mais que isso acaba em até 30 segundos. O que roda nas sandboxes continua.",
    opening: "Um navegador que ninguém está usando continuará com acesso por mais tempo.",
  },
  "login.secondFactor": {
    label: "Segundo fator de quem entra com senha",
    value: (rule: SecondFactorRule) => SECOND_FACTOR_NAMES[rule],
    closing:
      "Quem ainda não tem sai em até 30 segundos e liga o seu ao entrar de novo. Os tokens de API dessas contas param até lá.",
    opening: (to: SecondFactorRule) =>
      `${to === "admins" ? "Quem não administra" : "Qualquer conta com senha"} poderá entrar só com ela, e desligar o segundo fator que já tem. Uma senha vazada ou reaproveitada bastará para entrar.`,
  },
  "review.enabled": {
    label: "Revisor de código",
    value: allowed,
    closing:
      "As revisões na fila param. A que já começou pode seguir até o fim do prazo dela, mas não publica mais nada. Os gatilhos guardam a configuração.",
    opening:
      "Quem edita um gatilho poderá ligar o revisor, que lê textos de quem abre o MR ou PR e comenta nele. Um texto mal-intencionado pode levar o agente a copiar o próprio login para um comentário, que todos do repositório leem.",
  },
  "review.forkLogin": {
    label: "Login do agente em forks",
    value: allowed,
    closing: NEXT_REVIEW,
    opening:
      "O login e as chaves do agente irão à sandbox que lê o código de um fork. Quem escreveu esse código pode fazer o agente copiá-los, disfarçados, para um comentário do PR, que num repositório público qualquer pessoa lê. A plataforma só barra as formas mais simples.",
  },
  "review.maxDiffKB": {
    label: "Maior mudança revisada",
    value: kb,
    closing: NEXT_REVIEW,
    opening: "Mudanças maiores serão lidas, o que gasta mais do agente.",
  },
  "review.maxMinutes": {
    label: "Tempo de cada revisão",
    value: (n: number) => formatDuration(n * 60),
    closing: NEXT_REVIEW,
    opening: "Cada revisão poderá ocupar uma sandbox por mais tempo.",
  },
  "review.maxComments": {
    label: "Comentários por revisão",
    value: count,
    closing: NEXT_REVIEW,
    opening: "Uma revisão poderá publicar mais comentários no MR ou PR.",
  },
  "fix.enabled": {
    label: "Correção do CI",
    value: allowed,
    closing:
      "O agente não recebe mais falhas. A correção que ele já começou segue. Os gatilhos guardam a configuração.",
    opening:
      "Quem edita um gatilho poderá ligar a correção. O log do CI traz textos de dependências e de testes, e um texto mal-intencionado pode tentar dar ordens ao agente.",
  },
  "fix.pipelineFiles": {
    label: "Mudar o pipeline ao corrigir",
    value: allowed,
    closing: NEXT_LOOK,
    opening:
      "O agente poderá continuar depois de mudar os arquivos do pipeline. Um CI verde pode ser só uma verificação a menos.",
  },
  "fix.maxAttempts": {
    label: "Tentativas de correção por MR ou PR",
    value: count,
    closing: NEXT_LOOK,
    opening: "O agente poderá tentar mais vezes sozinho, o que gasta mais dele e do CI.",
  },
  "fix.logKB": {
    label: "Trecho do log do CI",
    value: kb,
    closing: "Vale a partir da próxima leitura do log.",
    opening:
      "O agente lerá um trecho maior, com mais texto de fora e mais chance de uma credencial passar pelo filtro.",
  },
  "split.enabled": {
    label: "Tarefas divididas",
    value: allowed,
    closing: "Ninguém divide outra tarefa, e nenhuma parte começa. As que já trabalham seguem.",
    opening:
      "Uma pessoa poderá pôr vários agentes para trabalhar ao mesmo tempo com a conta dela. Eles gastam mais e ocupam mais vagas.",
  },
  "split.maxParts": {
    label: "Partes por tarefa",
    value: count,
    closing: NEXT_PART,
    opening: "Uma só confirmação poderá começar mais agentes, com a conta e o gasto de quem confirma.",
  },
  "split.parallel": {
    label: "Partes ao mesmo tempo",
    value: count,
    closing: NEXT_PART,
    opening: "Uma tarefa poderá ocupar mais vagas de uma vez, e sobram menos para as outras.",
  },
  "blueprints.blockFrom": {
    label: "Impedir versões com falhas",
    value: (from: BlockFrom) => BLOCK_NAMES[from],
    closing: NEXT_IMAGE,
    opening: blockFromRisk,
  },
  "blueprints.unfixed": {
    label: "Contar falhas sem correção",
    value: (on: boolean) => (on ? "Contam" : "Não contam"),
    closing: NEXT_IMAGE,
    opening: "As falhas que ninguém corrigiu ainda deixam de impedir e viram aviso.",
  },
  "blueprints.unverified": {
    label: "Imagens não verificadas",
    value: (on: boolean) => (on ? "Impedir" : "Só avisar"),
    closing: `Sandboxes novas de um blueprint sem verificação em dia ${REFUSED}`,
    opening: "Imagens que não foi possível verificar valerão com um aviso, sem que se saiba que falhas têm.",
  },
  maintainersEdit: {
    label: "Maintainers agem no que é dos colegas",
    value: allowed,
    closing: "Vale na hora. O que eles já puseram para rodar continua.",
    opening:
      "Os maintainers poderão fazer os agentes agirem com a conta dos colegas, e editar os blueprints do time, que executam scripts nas sandboxes de quem os usa.",
  },
  teamAccounts: {
    label: "Contas de código do time",
    value: allowed,
    closing:
      "Continuam cadastradas, mas param: os gatilhos e agendamentos que as usam param também, e as tarefas em curso perdem o acesso ao repositório.",
    opening:
      "Quem cuida de um time poderá cadastrar uma conta que os membros usam sem ver o token, até em repositórios que eles não alcançam. As que estavam paradas voltam a funcionar.",
  },
  teamAccountsAnyRepo: {
    label: "Conta de time em qualquer repositório",
    value: allowed,
    closing: "As que estavam em todos param até alguém escolher os repositórios.",
    opening: "Uma conta de time poderá alcançar todos os repositórios que o token dela alcança.",
  },
  personalTokensOff: {
    label: "Contas de código com token pessoal",
    value: (off: boolean) => allowed(!off),
    closing:
      "Ninguém conecta uma conta nova com token: só pela aplicação do servidor, que precisa estar cadastrada em Acesso. As que já existem continuam.",
    opening: "Cada pessoa poderá colar um token pessoal, com as permissões e o prazo que ela escolher.",
  },
  boardMovers: {
    label: "Quem move cartões no quadro comanda o agente",
    value: allowed,
    closing: "Vale a partir do próximo movimento.",
    opening:
      "O dono de um gatilho poderá aceitar comandos de qualquer pessoa que mova cartões no quadro. O agente age com a conta do dono.",
  },
  "sharing.watch": {
    label: "Convidar para acompanhar uma sessão",
    value: allowed,
    closing: "Os convites em vigor acabam na hora, também para quem está vendo agora.",
    opening: "O dono poderá convidar alguém para ver a sessão dele ao vivo. Segredos que aparecem na tela são vistos.",
  },
  "sharing.suggest": {
    label: "Aceitar sugestões de quem acompanha",
    value: allowed,
    closing: "Os convites em vigor continuam, só para ver.",
    opening: "Quem é convidado poderá escrever sugestões. Nada chega ao agente sem o dono aceitar.",
  },
  "sharing.changes": {
    label: "Mostrar as mudanças a quem acompanha",
    value: allowed,
    closing: "Quem vê as mudanças perde o acesso na hora e continua vendo a tela. Permitir de novo não o devolve.",
    opening:
      "O dono poderá mostrar a quem convidou os commits e os diffs da sandbox inteira, também os das outras sessões, com o que não foi commitado. Um arquivo novo fora do .gitignore, como um .env, aparece com as senhas dele.",
  },
  "sharing.attachments": {
    label: "Mostrar os anexos a quem acompanha",
    value: allowed,
    closing:
      "Quem vê os anexos perde o acesso na hora, até num download no meio. O que já foi baixado fica com a pessoa, e permitir de novo não devolve o acesso.",
    opening:
      "O dono poderá deixar quem convidou baixar os arquivos enviados na sessão. Eles podem ter senhas e chaves, e o que se baixa não volta.",
  },
  "sharing.chatContent": {
    label: "Conversar com o agente pelo chat",
    value: allowed,
    closing: "Os próximos avisos levam só o link, e o que se escreve nos fios deixa de chegar ao agente.",
    opening:
      "O pedido e a resposta do agente saem para o serviço de chat, que os guarda fora da plataforma, e o dono da sessão responde por lá.",
  },
  "sharing.preview": {
    label: "Abrir o preview a quem acompanha",
    value: allowed,
    closing:
      "Quem está usando a aplicação perde o acesso na hora, até num download no meio. Permitir de novo não o devolve.",
    opening:
      "O dono poderá deixar quem convidou usar a aplicação de uma porta. Ela roda na sandbox, com o que a sandbox alcança, e a pessoa age nela como o dono agiria.",
  },
  "sharing.drive": {
    label: "Dar o controle de uma sessão",
    value: allowed,
    closing: "Quem está no controle o perde na hora. O que essa pessoa deixou rodando continua.",
    opening:
      "O dono poderá deixar um colega de time digitar no terminal dele. Quem digita alcança os segredos da sandbox e publica com as contas do dono.",
  },
  "sharing.driveSeconds": {
    label: "Maior prazo do controle",
    value: formatDuration,
    closing: "Vale para o próximo controle dado.",
    opening: "Quem recebe o controle poderá digitar na sessão do dono por mais tempo.",
  },
  "sharing.driveIdleSeconds": {
    label: "Espera pelo dono ausente",
    value: formatDuration,
    closing: "Vale já para quem está no controle: ele acaba se o dono está há mais tempo sem usar a plataforma.",
    opening: "Quem está no controle poderá digitar por mais tempo sem o dono por perto.",
  },
  "sharing.handoff": {
    label: "Passar o trabalho adiante",
    value: allowed,
    closing: "As ofertas sem resposta acabam na hora. O que já foi aceito fica com quem aceitou.",
    opening: "O dono poderá passar o branch e um resumo do trabalho a outra pessoa, que continua numa sandbox dela.",
  },
  "sharing.outsideTeam": {
    label: "Convidar quem é de fora do time",
    value: allowed,
    closing: "Os convites e as ofertas a quem é de fora acabam na hora.",
    opening:
      "O dono poderá convidar qualquer pessoa da plataforma, ou passar o trabalho a ela, e não só quem é do time.",
  },
  "sharing.maxSeconds": {
    label: "Maior prazo de um convite",
    value: formatDuration,
    closing: "Os convites em vigor que passam do novo prazo são encurtados.",
    opening: "Quem é convidado poderá ver a sessão, e os segredos que aparecerem nela, por mais tempo.",
  },
  "recording.enabled": {
    label: "Gravar sessões",
    value: allowed,
    closing: "As gravações em andamento param na hora. As que já existem ficam com quem gravou, até o prazo.",
    opening:
      "Cada pessoa poderá gravar a tela das próprias sessões, e só ela vê a gravação. Quem acompanha é avisado. Uma senha que apareça na tela, e a plataforma não conheça, fica guardada.",
  },
  "recording.keepDays": {
    label: "Prazo das gravações",
    value: days,
    closing: "Vale já para as que existem: as que passaram do novo prazo são apagadas, sem volta.",
    opening: "As próximas gravações ficarão guardadas por mais tempo, com o que tiver aparecido na tela.",
  },
  "recording.sessionMB": {
    label: "Tamanho de cada gravação",
    value: (n: number) => `${n} MB`,
    closing: "Vale já para as que estão em andamento, que param ao chegar nele.",
    opening: "Cada gravação poderá guardar mais da sessão, e ocupar mais do banco da plataforma.",
  },
  "recording.personMB": {
    label: "Espaço de cada pessoa para gravações",
    value: (n: number) => `${n} MB`,
    closing: "Quem já passou dele não grava mais até apagar alguma. Nada é apagado.",
    opening: "Cada pessoa poderá ocupar mais do banco da plataforma com gravações.",
  },
  noWebhooks: {
    label: "Webhooks levam o que é dos times",
    value: (closed: boolean) => allowed(!closed),
    closing: "Vale a partir da próxima entrega. Os webhooks continuam cadastrados.",
    opening:
      "O que é dos times passa a sair também pelos webhooks deles e pelos pessoais, para os endereços já cadastrados.",
  },
  "apiTokens.enabled": {
    label: "Tokens de API",
    value: allowed,
    closing: "Todos param na hora, sem ser apagados: voltam a valer se a regra for reaberta.",
    opening:
      "Cada pessoa poderá criar tokens que agem por ela fora do navegador. Os que já existem e não venceram voltam a valer.",
  },
  "apiTokens.maxDays": {
    label: "Maior validade de um token",
    value: days,
    closing: "Vale também para os que já existem, desde a criação deles.",
    opening: "Um token que vazar poderá ser usado por mais tempo.",
  },
  "apiTokens.loginDays": {
    label: "Entrar de novo para os tokens e o chat valerem",
    value: (n: number) => (n === 0 ? "Não exige" : `A cada ${days(n)}`),
    closing: `Vale também para os tokens e as contas de chat que já existem. ${TOKENS_COUNT_LOGINS}`,
    opening: (to: number) =>
      to === 0
        ? "Um token ou uma conta de chat continua valendo mesmo que a pessoa nunca mais entre na plataforma."
        : "Um token ou uma conta de chat valerá por mais tempo sem a pessoa entrar na plataforma.",
  },
  "profiles.personalSkills": {
    label: "Skills pessoais",
    value: allowed,
    closing: "Saem das próximas entregas às sandboxes, sem ser apagadas.",
    opening: "Cada pessoa poderá guardar skills próprias, que vão às sandboxes dela.",
  },
  "profiles.commands": {
    label: "Skills com scripts e comandos",
    value: allowed,
    closing: "Saem das próximas entregas às sandboxes, sem ser apagadas.",
    opening: "As skills poderão levar scripts e comandos, que o agente executa nas sandboxes de quem as usa.",
  },
  "profiles.maxFileKb": {
    label: "Tamanho de cada arquivo de skill",
    value: kb,
    closing: NEXT_SAVE,
    opening: "Cada skill poderá levar arquivos maiores às sandboxes.",
  },
  "profiles.maxFiles": {
    label: "Arquivos por skill",
    value: count,
    closing: NEXT_SAVE,
    opening: "Cada skill poderá levar mais arquivos às sandboxes.",
  },
  "profiles.maxSkills": {
    label: "Skills por perfil",
    value: count,
    closing: NEXT_SAVE,
    opening: "Cada perfil poderá levar mais skills às sandboxes.",
  },
  "profiles.personalPlaybooks": {
    label: "Playbooks pessoais",
    value: allowed,
    closing: "Ninguém poderá usar os seus em trabalho novo; o que já roda sozinho continua.",
    opening: "Cada pessoa poderá guardar pedidos prontos só dela.",
  },
  "profiles.maxPlaybooks": {
    label: "Playbooks por perfil",
    value: count,
    closing: NEXT_SAVE,
    opening: "Cada perfil poderá guardar mais playbooks.",
  },
  "profiles.maxLevelKb": {
    label: "Tamanho de cada perfil",
    value: kb,
    closing: NEXT_SAVE,
    opening: "Cada perfil poderá levar mais conteúdo às sandboxes.",
  },
  "profiles.personalMcp": {
    label: "Servidores MCP pessoais",
    value: allowed,
    closing: "Os agentes deixam de alcançá-los na hora, sem que sejam apagados.",
    opening:
      "Cada pessoa poderá dar aos agentes dela ferramentas de fora, com a própria credencial. O que esses servidores devolvem é escrito por terceiros.",
  },
  "profiles.mcpLogins": {
    label: "Login de cada pessoa em servidores MCP",
    value: allowed,
    closing: "Os agentes deixam de alcançá-los na hora. As conexões ficam guardadas até cada pessoa desfazer a sua.",
    opening:
      "Os agentes de cada pessoa poderão usar um servidor de fora com tudo o que a conta dela permitir ali. O token fica na plataforma.",
  },
  "profiles.maxMcpServers": {
    label: "Servidores MCP por perfil",
    value: count,
    closing: NEXT_SAVE,
    opening: "Cada perfil poderá levar mais servidores às sandboxes.",
  },
  "profiles.maxMcpKb": {
    label: "Resposta de um servidor MCP",
    value: kb,
    closing: "Vale no próximo pedido: uma resposta maior é recusada.",
    opening: "Os agentes poderão receber respostas maiores de fora.",
  },
  "profiles.mcpSeconds": {
    label: "Espera por um servidor MCP",
    value: (n: number) => formatDuration(n),
    closing: "Vale no próximo pedido.",
    opening: "Um pedido poderá ficar aberto por mais tempo.",
  },
  "authorship.commit": {
    label: "Identificar o agente nos commits",
    value: onOff,
    changing: "Vale para as sessões que abrirem depois. Com a conta do time, os commits saem sempre identificados.",
  },
  "authorship.mergeRequest": {
    label: "Identificar o agente nos MRs e PRs",
    value: onOff,
    changing: "Vale para os próximos MRs e PRs. Com a conta do time, eles saem sempre identificados.",
  },
  "authorship.comment": {
    label: "Identificar o agente nos comentários",
    value: onOff,
    changing: "Vale para os próximos comentários.",
  },
  "authorship.sessionLink": {
    label: "Pôr o endereço da sessão no git",
    value: onOff,
    opening:
      "O endereço da plataforma passa a aparecer nos MRs e nas issues, para quem lê o repositório. Só o dono abre a sessão.",
    closing: "Vale para o que for escrito a partir de agora. Os endereços já publicados continuam no git.",
  },
  "authorship.label": {
    label: "Label dos MRs do agente",
    value: (name: string) => name || "Nenhuma",
    changing: "Vale para os próximos MRs e PRs.",
  },
  "authorship.teamsChange": {
    label: "Times mudam a identificação do agente",
    value: allowed,
    opening:
      "Cada time poderá deixar de identificar o agente, ou publicar o endereço da sessão. O que os times já tinham escolhido volta a valer.",
    closing: "O que cada time escolheu deixa de ter efeito, e todos seguem a organização.",
  },
}

/** Uma regra que esta interface ainda não conhece aparece pelo nome, e não some. */
export function describeRule(rule: string): PolicyRule {
  return POLICY_RULES[rule] ?? { label: rule, value: (value: unknown) => JSON.stringify(value) }
}

/** O risco de abrir a regra; vazio se ela não tem um. */
export function openingOf(rule: string, to: unknown, from: unknown): string | undefined {
  const { opening } = describeRule(rule)
  return typeof opening === "function" ? opening(to as never, from as never) : opening
}

/** Quantos editores no navegador estão abertos: proibi-los encerra todos. */
export function webEditorsNote({ data, isError }: { data?: WebEditorUse; isError: boolean }): string | undefined {
  if (isError) return "Não foi possível contar os editores abertos."
  if (!data) return undefined
  if (data.editors === 0) return "Nenhum editor aberto agora."
  return data.editors === 1 ? "1 editor aberto agora." : `${data.editors} editores abertos agora.`
}

/** O que falta para o editor no navegador funcionar nesta instalação, mesmo com a regra ligada. */
export const WEB_EDITOR_MISSING: Record<WebEditorMissing, string> = {
  domain: "Falta o domínio de preview na instalação: sem ele, o editor não abre.",
  image: "Falta a imagem do editor na instalação: sem ela, ele não abre.",
}

/** Quantas sandboxes têm Docker: proibi-lo não o tira delas. */
export function dockerInUse(count: number | undefined, allowed: boolean): string | undefined {
  if (!count) return undefined
  const [has, keep] = count === 1 ? ["1 sandbox", "continua"] : [`${count} sandboxes`, "continuam"]
  return allowed ? `${has} com Docker hoje.` : `${has} de antes ${keep} com Docker.`
}
