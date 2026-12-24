# 07 — Frontend e temas

## Stack

| Necessidade | Escolha |
|---|---|
| Base | React + TypeScript (strict), Vite |
| Componentes | **shadcn/ui** sobre **Base UI** (primitiva padrão do shadcn desde jul/2026) + Tailwind CSS v4 |
| Dados do servidor | TanStack Query |
| Roteamento | TanStack Router |
| Tabelas | TanStack Table (base do data table do shadcn) |
| Terminal | xterm.js |
| Diff e editor | Monaco (`DiffEditor`) |
| Formulários | React Hook Form + Zod |
| Gráficos | Componente Chart do shadcn (Recharts) |
| Notificações e ícones | Sonner, lucide-react |

Decisão registrada em [ADR 0006](../adr/0006-frontend-shadcn-ui.md).

## Princípios de interface

- **Desktop é o dispositivo principal**, mas a UI é responsiva e funciona em telas menores.
- A tela da sessão combina **timeline do agente**, **terminal**, **diff** e **preview**. O terminal é recurso de primeira classe.
- Estados de loading, erro e vazio em todas as telas.
- Acessibilidade WCAG 2.1 AA.
- **Nenhuma cor, fonte ou raio fixo no código.** Tudo vem dos tokens do tema (`bg-primary`, `text-muted-foreground`, `rounded-lg` ligado a `--radius`). Item obrigatório de revisão.

## Validação com impeccable

Toda tela ou componente novo passa pela skill **impeccable** (crítica de UX, hierarquia visual, acessibilidade, estados, responsividade, valores fixos fora do design system) antes de ser considerado pronto. Os achados são corrigidos e a tela é revalidada.

O impeccable também entra na fase de desenho, para definir a direção visual e os tokens antes de codar as telas.

## Telas principais

| Tela | Conteúdo |
|---|---|
| Sessões | Lista com status, blueprint, client, repositório, custo; ações rápidas |
| Sessão | Timeline, terminal, diff, preview, MRs ligados, botão de IDE no navegador |
| Alertas | Sino no cabeçalho com as sessões que precisam da pessoa, de qualquer sandbox; contagem no título da aba; notificação do sistema opcional; `Ctrl+Shift+L` vai à próxima |
| Busca | Campo e filtros no topo da barra lateral, e a paleta "Ir para" (`Ctrl+Shift+K`) em qualquer tela |
| Nova sessão | Blueprint, repositório, client, modo (interativo ou tarefa), prompt inicial |
| Blueprints | Catálogo, versões, status do build |
| Secrets | Escopos e referências (valores nunca são exibidos depois de salvos) |
| Regras | Gatilhos de webhook e suas ações |
| Administração | Usuários, times, clients habilitados, temas, auditoria |

## Busca

O campo da barra lateral e a paleta usam a mesma busca, em `web/src/features/sessions/search.ts`. Ela olha título, repositório, branch, id, dono, nome e assunto da sessão e as últimas linhas da tela, sem diferenciar acento nem maiúscula. Várias palavras se somam. Na paleta, título e assunto pesam mais que a saída.

- A busca roda no navegador, sobre a lista que a interface já carrega. Se a lista passar a ser paginada, as funções desse arquivo viram consultas à API.
- Cada resultado mostra o trecho que casou. Os filtros não mudam a contagem de quem espera a pessoa.
- Escolher uma sandbox suspensa só a mostra na barra lateral: retomar continua sendo uma ação da pessoa.
- Setas e Enter escolhem. Esc fecha a busca e devolve o foco de onde ele veio.
- Atalhos novos usam Ctrl+Shift e não podem repetir um que o terminal ou um agente use. Confira os padrões de cada agente antes de escolher a tecla.

## Quem pode o quê

A interface não compara papel nem dono. A API devolve, em `can`, o que a pessoa pode fazer na organização (`GET /me`), em cada time e em cada recurso, e a tela usa `allows` (`web/src/lib/permissions.ts`) para mostrar ou esconder a ação.

- Sandbox de outra pessoa aparece na barra lateral, sem as sessões, que também ficam fora da visão geral, dos avisos, da paleta e dos atalhos.
- "Quem vê" escolhe o time ao criar sandbox, gatilho, agendamento, blueprint ou nota. Quem não está em nenhum time não vê o campo.
- Configurações > Times aparece para quem administra e para quem está em algum time. Os membros só leem; os maintainers cuidam dos membros.
- Os textos sobre o que os maintainers podem seguem a regra em vigor no time escolhido.
- Quando o detalhe de uma ação é só do dono (`detailHidden`), a auditoria e a atividade dizem isso.

## Duplicar um cadastro

As listas de Configurações têm a ação **Duplicar**, que abre o formulário de criação preenchido. Nada é gravado até a pessoa salvar, e quem decide é a mesma rota de criar. O blueprint é a exceção: a cópia é feita no servidor e abre no editor.

- O que a cópia leva está em `web/src/features/settings/duplicate/drafts.ts`, uma função por cadastro. Cada uma lista os campos que copia: um campo novo não entra sozinho.
- Segredo não é copiado, e o formulário diz o que informar de novo. O que é de um colega vem sem a conta dele, sem quem ele liberou e sem um time em que a pessoa não cria.
- O que age sozinho nasce parado: agendamento e webhook pausados, provedor de login desligado e agente fora da homologação. O gatilho não tem pausa, então o formulário só cria depois de a pessoa marcar que ele já nasce ligado.
- O time leva as regras, os limites e os repositórios; as pessoas ficam de fora. O token leva só o que a pessoa ainda pode dar.
- Onde a linha já tem duas ações, Duplicar e apagar vão para o menu "…" (`RowMenu`).
- O foco abre no nome. Esc e Cancelar o devolvem ao botão de origem.
- Instruções de perfil não têm a ação, porque há uma só por nível. Os temas também não: a interface não os cria.

## Cabeçalho do terminal

O título da sessão tem prioridade: é ele que diz em qual sessão se está digitando. O cabeçalho mede a própria largura, e não a da janela, porque a barra lateral aberta muda a conta. As regras estão em `web/src/features/header`.

- As ações que não cabem vão para o menu "…", da menos usada para a mais usada. Encerrar fica sempre à vista.
- Com o sino no menu, é o "…" que mostra quantas sessões esperam a pessoa.
- Um painel aberto pelo menu devolve o foco ao "…", e girar o aparelho não o fecha.
- Título longo perde o meio, e não o fim. Se outra sessão começa e termina igual, fica à vista um trecho que só este tem. O nome inteiro está no nome acessível e no painel do título.
- Ação nova no cabeçalho entra em `header-space.ts`, com a largura a partir da qual aparece.
- Com alguém acompanhando a sessão, Compartilhar não vai para o menu: quem é dono precisa ver isso em qualquer largura.

## Acompanhar a sessão de outra pessoa

A tela fica em `web/src/features/sharing` e tem o próprio endereço, `#/compartilhada/<id>`. Não reaproveita o componente do terminal, que digita, anexa e copia.

- Usa as colunas e linhas da tela do dono. A letra se ajusta à área, de 11 a 16 px; se nem a menor couber, a área rola.
- Nenhuma tecla é do terminal: Tab sai dele, e as setas rolam a área.
- Fechada com 4403, 4404, 4409 ou 4429, mostra o motivo e não reconecta sozinha. Com 4429, que é gente ou janela demais, há um botão para tentar de novo. Em outra queda, confere na lista de convites se o seu ainda vale antes de tentar de novo, porque o navegador não conta por que um WebSocket foi recusado.
- Quem entra aparece ao dono num aviso, uma vez por convite, e no botão do cabeçalho, sem deslocar os vizinhos.

### Mostrar mudanças e anexos

- As chaves ficam no painel de compartilhar, recolhidas sob o nome da pessoa. A linha recolhida diz o que ela vê, e o texto ao lado de cada chave, o que ligar mostra.
- Quem acompanha as abre em painéis próprios, que usam a lista e o diff do dono, sem a linha do tempo.
- Perdida a permissão, o painel fecha, o download para, um aviso diz o quê, e o que já tinha vindo sai do cache.

### Dar e assumir o controle

- **A faixa do dono fica acima do terminal enquanto durar o controle**, com quem é, até quando e como retomar. Não some sozinha nem se fecha.
- O aviso vem antes de dar, num diálogo, com o que a pessoa passa a alcançar. A confirmação não é o foco inicial de nada no terminal.
- Quem recebe precisa clicar em **Assumir o controle**: a tela não passa a aceitar teclas sozinha, porque a pessoa poderia estar digitando em outro lugar.
- Assumir remonta a tela. O que se digita antes de ela aparecer é descartado, e não guardado.
- Fechada com 4410, volta a só ver e diz o motivo num aviso. No toque, usa o campo e as teclas do terminal, sem **Anexar**.

### Sugestões

- **O painel do dono nunca abre sozinho nem tem atalho.** Ele está digitando no terminal: um painel que tomasse o foco receberia o Enter. A chegada é um aviso só, sem roubar o foco, e o botão **Sugestões** com a contagem.
- Ao abrir, o foco vai para o título, e não para **Aceitar**. Ao aceitar, volta ao terminal.
- **Aceitar** bloqueado continua focável (`aria-disabled`), com o motivo escrito acima. A lista de sessões atrasa alguns segundos: quem decide é a sandbox, e a recusa dela aparece no mesmo lugar.
- No campo de quem sugere, Enter sozinho não envia: o botão e Ctrl ou ⌘ com Enter, sim.
- Uma sugestão marca a sessão na lista e nos alertas, mas o que o próprio agente espera vem antes.
- No celular, o painel sobe da base da tela.

## Passar o trabalho adiante

As telas ficam em `web/src/features/handoff`. A oferta recebida abre por cima da tela em que a pessoa está, com o endereço `#/recebida/<id>`, que também sobrevive ao login.

- O resumo recebido é texto puro, sem links nem Markdown, e vem antes das escolhas da sandbox.
- A confirmação do que não foi enviado vale para o que a pessoa leu: se a sandbox responder outra coisa depois, a marca cai.
- Um erro ao oferecer mantém o texto escrito.

## Tarefas divididas

As telas ficam em `web/src/features/splits`, no lugar da sessão, com o endereço `#/dividida/<id>`. O link na barra lateral conta as tarefas que esperam a pessoa.

- A proposta de um agente abre como um formulário: a pessoa lê e muda cada texto, e é isso que os agentes recebem. **Confirmar e começar** não recebe o foco sozinho.
- O texto pedido, a pergunta e o relato de um agente são texto puro, sem links nem Markdown.
- Só a parte que espera a pessoa tem o botão principal, **Responder**. O que apaga uma sandbox ou dispensa trabalho pede confirmação antes.

## Digitar antes de o terminal abrir

O que a pessoa digita enquanto a sessão conecta fica guardado e é enviado, na ordem, quando o terminal abre (`web/src/lib/early-input.ts`).

- O terminal só conta como aberto na primeira saída dele, e não quando o WebSocket conecta: antes de o tmux assumir, um Enter vira quebra de linha.
- Só vale para a primeira conexão da tela. Numa reconexão nada é guardado: um Enter dado às cegas poderia confirmar algo que a pessoa não viu. Trocar de sessão também joga fora o que esperava.
- Passou de 5 segundos ou de 64 mil caracteres, tudo é descartado, nunca só um pedaço. Colagem com mais de uma linha não espera, porque cada quebra chegaria como um Enter.
- Enquanto nada é aceito, a faixa acima do terminal diz isso. No toque, a mensagem recusada continua no campo.

## Celular e tablet

Com o dedo como apontador, a sessão ganha um campo para escrever ao agente e as teclas que o teclado virtual não tem (Esc, Enter, setas, Tab, Ctrl+C, colar). A altura da tela acompanha o teclado virtual, para ele não cobrir o prompt.

## Login do agente

Quando aparece no terminal um endereço que parece de autenticação, a interface mostra de qual site ele é, com os botões de abrir e copiar. Vale para qualquer agente e em qualquer tela. Os demais endereços são clicáveis no terminal. Com a sessão compartilhada, a faixa avisa que o link e o código também são vistos e oferece parar.

Limite conhecido: agentes cujo login volta para `http://localhost:<porta>` não concluem, porque a volta acontece no aparelho da pessoa, e não na sandbox. Para eles, o adaptador precisa usar o login por código de dispositivo.

## Temas instaláveis

> **Tema é dado, não código.** Instalado em tempo de execução pela administração, sem rebuild nem deploy, e sem JS ou CSS livre. Decisão em [ADR 0007](../adr/0007-temas-como-dados.md).

> **Implementado hoje:** manifesto JSON com cores, `radius` e `productName`; validação de valores e de contraste AA (abaixo do mínimo, a instalação é recusada); prévia só para o administrador, ativação para toda a organização e volta ao padrão. Variáveis que a plataforma não usa são ignoradas e listadas na instalação. **Ainda não:** pacote `.zip`, logo, favicon, fontes, cores de terminal e diff em `x-platform` (o terminal aceita os tokens `terminal-*` em `cssVars`) e tema por time.

> **A marca não é trocada pelo tema.** Com um tema instalado, o R de prompt continua, com o `>` na cor `primary` dele, e o nome ao lado é o `productName`. O ícone da aba é um arquivo fixo e não muda. Os campos `logo` e `favicon` abaixo são o formato previsto, e hoje não têm efeito. As regras da marca estão em [DESIGN.md](../../DESIGN.md#marca).

### Formato do pacote

O pacote é um `.zip` (manifesto + assets) ou só o manifesto JSON. O manifesto segue o formato `registry:theme` do shadcn, para que temas feitos em ferramentas compatíveis possam ser importados direto. A extensão `x-platform` cobre o que o shadcn não cobre.

```json
{
  "$schema": "https://ui.shadcn.com/schema/registry-item.json",
  "name": "acme-corp",
  "type": "registry:theme",
  "title": "ACME Corp",
  "version": "1.2.0",
  "cssVars": {
    "theme": { "font-sans": "AcmeSans, sans-serif", "radius": "0.5rem" },
    "light": { "background": "oklch(1 0 0)", "primary": "oklch(0.55 0.22 262)" },
    "dark":  { "background": "oklch(0.15 0 0)", "primary": "oklch(0.70 0.16 254)" }
  },
  "x-platform": {
    "brand": {
      "productName": "ACME Agents",
      "logo": "assets/logo.png",
      "logoDark": "assets/logo-dark.png",
      "favicon": "assets/favicon.png"
    },
    "fonts": [
      { "family": "AcmeSans", "file": "assets/acme-sans.woff2", "weight": "400 700" }
    ],
    "terminal": {
      "light": { "background": "#ffffff", "foreground": "#1a1a1a" },
      "dark":  { "background": "#0f0f10", "foreground": "#e5e5e5" }
    },
    "diff": { "added": "oklch(0.72 0.15 150)", "removed": "oklch(0.65 0.2 25)" }
  }
}
```

### Funcionamento

```mermaid
flowchart LR
    admin[Admin envia pacote] --> ts[Theme Service]
    ts --> val{Validação}
    val -->|reprovado| err[Erro detalhado]
    val -->|aprovado| store[(Postgres + MinIO)]
    store --> prev[Prévia só na sessão do admin]
    prev --> act[Ativação<br/>org ou time]
    act --> css[GET /api/theme.css<br/>cache + ETag]
    css --> app[Web UI]
```

- O backend gera o CSS final a partir dos tokens: `:root { ... }`, `.dark { ... }` e `@font-face { ... }`.
- O frontend carrega o `theme.css` antes de renderizar, para a tela não piscar com o tema padrão.
- **Escopo:** tema padrão da organização, com opção de sobrescrever por time. O usuário escolhe só o modo (claro, escuro ou do sistema).
- **Ciclo de vida:** instalar → pré-visualizar → ativar → voltar à versão anterior com um clique.
- O tema padrão da plataforma não pode ser removido e serve de fallback.

### Segurança dos temas

| Risco | Controle |
|---|---|
| CSS injection (vazamento via `url()`, overlay de phishing) | Só nomes de tokens conhecidos; valores validados por tipo (cor oklch/hex/rgb, tamanho, nome de fonte). Nenhum CSS livre |
| JS embutido | Pacote sem scripts. SVG rejeitado (aceitar PNG/WebP) ou sanitizado |
| Assets externos | Fontes e imagens dentro do pacote, servidas pela plataforma. CSP bloqueia origens externas |
| Arquivos abusivos | Limite de tamanho, checagem de MIME, proteção contra zip bomb |
| Quem instala | Permissão `theme:manage`; instalação e ativação auditadas |

### Validação de qualidade do tema

- **Contraste WCAG AA automático** na instalação, nos modos claro e escuro, para os pares de tokens (`primary` × `primary-foreground`, `background` × `foreground`, `muted` × `muted-foreground`, etc.). Abaixo do mínimo, o tema não é ativado ou é ativado com alerta, conforme política.
- A tela de temas e a prévia passam pelo impeccable, e as telas principais são revalidadas com o tema da empresa aplicado.
