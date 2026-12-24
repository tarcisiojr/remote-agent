---
name: Remote Agents
description: Plataforma para operar agentes de código em ambientes remotos pelo navegador.
colors:
  petrol: "oklch(0.47 0.085 205)"
  petrol-dark: "oklch(0.74 0.1 200)"
  cool-paper: "oklch(0.985 0.003 230)"
  cool-paper-raised: "oklch(0.995 0.002 230)"
  slate-ink: "oklch(0.21 0.012 235)"
  quiet-ink: "oklch(0.48 0.014 235)"
  console-shelf: "oklch(0.965 0.006 228)"
  shelf-selected: "oklch(0.925 0.01 222)"
  hairline: "oklch(0.905 0.007 225)"
  night-room: "oklch(0.26 0.008 235)"
  night-shelf: "oklch(0.23 0.008 235)"
  night-ink: "oklch(0.93 0.005 225)"
  signal-green: "oklch(0.52 0.13 145)"
  signal-yellow: "oklch(0.6 0.14 70)"
  alarm-red: "oklch(0.53 0.2 27)"
typography:
  title:
    fontFamily: "Geist Variable, ui-sans-serif, system-ui, sans-serif"
    fontSize: "1rem"
    fontWeight: 600
    lineHeight: 1.4
  body:
    fontFamily: "Geist Variable, ui-sans-serif, system-ui, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: 1.45
  label:
    fontFamily: "Geist Variable, ui-sans-serif, system-ui, sans-serif"
    fontSize: "0.75rem"
    fontWeight: 500
    lineHeight: 1.3
  mono:
    fontFamily: "Geist Mono Variable, ui-monospace, monospace"
    fontSize: "0.8125rem"
    fontWeight: 400
    lineHeight: 1.4
rounded:
  sm: "4.8px"
  md: "6.4px"
  lg: "8px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "12px"
  lg: "16px"
  xl: "24px"
components:
  button-primary:
    backgroundColor: "{colors.petrol}"
    textColor: "{colors.cool-paper}"
    rounded: "{rounded.md}"
    height: "32px"
    padding: "0 12px"
  session-row:
    backgroundColor: "{colors.console-shelf}"
    textColor: "{colors.slate-ink}"
    rounded: "{rounded.md}"
    height: "32px"
    padding: "0 8px"
  session-row-selected:
    backgroundColor: "{colors.shelf-selected}"
    textColor: "{colors.slate-ink}"
---

# Design System: Remote Agents

## 1. Overview

**Creative North Star: "A Sala de Controle Silenciosa"**

Uma sala de controle onde vários processos correm ao mesmo tempo e ninguém precisa gritar. A interface acompanha muitas sessões de agentes com calma: o estado de cada uma é legível de relance, e a cor só aparece quando algo merece atenção. O terminal e a saída dos agentes são o trabalho; todo o resto é moldura silenciosa.

A densidade é média-compacta: linhas de 32px, espaçamento contido (4–16px na maior parte da tela) e hierarquia por peso e tom, não por tamanho. Deve funcionar num monitor de 27" e num tablet sem obrigar o dev a rolar para achar o que importa. O sistema rejeita explicitamente o template de dashboard SaaS, o painel corporativo pesado, a estética "neon hacker" e o visual de "brinquedo de IA".

O tema segue o sistema operacional. Claro e escuro são igualmente cuidados: o claro é papel frio, o escuro é uma sala à noite, nunca preto puro.

**Key Characteristics:**
- Neutros levemente frios (matiz 225–235) em vez de cinza neutro.
- Um único acento, verde-petróleo, reservado a seleção, foco, ação principal e "saída nova".
- O acento é deliberadamente distante do laranja do Claude Code: a plataforma é neutra em relação aos clients que hospeda.
- Status sempre com ícone + texto; a cor reforça, nunca carrega sozinha.
- Tipografia de uma família (Geist) com a variante mono para tudo que é máquina.
- Plano por padrão: profundidade por camadas de tom, não por sombra.

## 2. Colors

Neutros frios e silenciosos, com um verde-petróleo que só aparece quando há algo para ver.

### Primary
- **Verde-Petróleo** (`oklch(0.47 0.085 205)`; no escuro `oklch(0.74 0.1 200)`): ação principal, item selecionado, anel de foco, cursor do terminal e o marcador de "saída nova não vista".

### Neutral
- **Papel Frio** (`oklch(0.985 0.003 230)`): fundo da área de trabalho no tema claro.
- **Papel Elevado** (`oklch(0.995 0.002 230)`): popovers no tema claro.
- **Prateleira do Console** (`oklch(0.965 0.006 228)`): barra lateral, a segunda camada neutra.
- **Prateleira Selecionada** (`oklch(0.925 0.01 222)`): fundo do item de sessão ativo ou em hover.
- **Tinta Ardósia** (`oklch(0.21 0.012 235)`): texto principal.
- **Tinta Quieta** (`oklch(0.48 0.014 235)`): metadados, tempos relativos, texto secundário.
- **Fio de Cabelo** (`oklch(0.905 0.007 225)`): divisores e bordas.
- **Sala à Noite** (`oklch(0.26 0.008 235)`), **Prateleira Noturna** (`oklch(0.23 0.008 235)`), **Tinta Noturna** (`oklch(0.93 0.005 225)`): os equivalentes do tema escuro. A interface escura fica alguns tons acima do fundo do terminal (`oklch(0.16 0.008 235)`), para que ele se destaque.

### Status
- **Sinal Verde** (`oklch(0.52 0.13 145)`): sessão ativa (saída recente).
- **Sinal Amarelo** (`oklch(0.6 0.14 70)`): conectando, reconectando.
- **Alarme** (`oklch(0.53 0.2 27)`): erro, sandbox offline, ação destrutiva.

### Named Rules
**The Quiet Room Rule.** O verde-petróleo ocupa menos de 10% de qualquer tela. Se dá para ver o acento sem nada pedir atenção, há acento demais.

**The Neutral Host Rule.** Nada de laranja/terracota (associado ao Claude Code) nem roxo de "produto de IA": a plataforma hospeda vários clients e não veste a cor de nenhum.

**The Never Alone Rule.** Nenhum status é comunicado só por cor: sempre ícone com forma distinta e texto ao lado.

**The Token Only Rule.** Nenhum componente usa cor fixa. Tudo sai das variáveis do tema, porque a empresa pode instalar o próprio tema. O contraste AA de todos os pares é verificado em `web/src/lib/theme-tokens.test.ts`.

## 3. Typography

**Body Font:** Geist Variable (com ui-sans-serif, system-ui)
**Mono Font:** Geist Mono Variable (com ui-monospace)

**Character:** Uma família técnica e neutra, que some atrás do conteúdo. A mono marca o que vem da máquina: nomes de sessão, previews de saída, caminhos, o terminal.

### Hierarchy
- **Title** (600, 1rem, 1.4): título da área principal e nome da sessão em foco.
- **Body** (400, 0.875rem, 1.45): textos de interface, mensagens, descrições.
- **Label** (500, 0.75rem, 1.3): metadados, tempos relativos, rótulos de status, títulos de grupo na lateral.
- **Mono** (400, 0.8125rem, 1.4): previews de saída, nomes de sessão e sandbox, caminhos; o terminal usa a mesma família.

### Named Rules
**The Machine Voice Rule.** Texto produzido por máquina (saída, ids, caminhos) é sempre mono; texto escrito para pessoas é sempre sans.

## 4. Elevation

Plano por padrão. Profundidade vem de camadas de tom: a lateral é uma prateleira levemente mais escura que a área de trabalho, e o item selecionado escurece mais um passo. Sombras só aparecem em superfícies que flutuam sobre o conteúdo (popover, menu, painel lateral no tablet), e sempre suaves.

### Named Rules
**The Flat Desk Rule.** Nada repousa sobre cartões com sombra. Se um bloco precisa de sombra para se separar, falta contraste de tom.

## 5. Components

### Marca
O **R de prompt**: um R feito de uma haste, do `>` e do `_` do terminal. Na interface, use sempre `web/src/components/brand.tsx`: `Brand` traz o nome ao lado, e `BrandMark`, só a marca.

- **Desenho:** grade de 64, traço de 8, pontas redondas. Haste e `_` na tinta do texto em volta, `>` em verde-petróleo (`--primary`). Sobre fundo petróleo, tudo em Papel Frio.
- **Nome ao lado:** Geist Mono, peso 500, `remote agents` em minúsculas. É a única exceção à regra Machine Voice. Em texto corrido, títulos e aba, "Remote Agents". O nome que a organização escolher aparece como ela escreveu.
- **Área livre:** pelo menos a espessura do traço, 1/8 do lado, em toda a volta.
- **Tamanho mínimo:** 16 px só a marca. Na interface, 20 px na lateral e no cabeçalho e 32 px no login, na espera e no erro.
- **Lateral recolhida:** só a marca, no cabeçalho. No celular, nem ela: o espaço é do título.
- **Acessibilidade:** decorativa ao lado do nome; sozinha, leva o nome do produto em `label`. O `>` tem ao menos 3:1 sobre os fundos da interface, nos dois temas.
- **Arquivos:** `web/public/favicon.svg` (segue o tema do navegador), `favicon.png` (reserva, 32 px) e `apple-touch-icon.png` (180 px); `docs/assets/logo-*.svg` para o README, com o nome em curvas. A Geist Mono usa a licença OFL 1.1, que permite o desenho das letras em imagens; a fonte em si não é distribuída ali. O que é arquivo não segue o tema instalado: mudou o verde-petróleo, gere-os de novo.
- **Não faça:** girar, inclinar, contornar, pôr sombra, gradiente ou animação; trocar a cor do `>` por uma de status; usar a marca como ícone de sessão ou de agente, ou no lugar do indicador de carregamento; separar as três partes; pôr a marca sobre foto ou cor que não seja da interface ou o petróleo.

### Buttons
- **Shape:** cantos levemente curvos (6,4px).
- **Primary:** verde-petróleo com texto papel frio, 32px de altura. Uma ação principal por área.
- **Ghost / Outline:** para ações secundárias no cabeçalho da sessão (anexar, reconectar, menu).
- **Hover / Focus:** troca de tom em 150ms; foco visível com anel verde-petróleo.

### Cabeçalho do terminal
- **Prioridade:** o título, em mono e peso 600, com ao menos 12 letras em 320px; depois Encerrar e o menu "…". As demais ações entram conforme a largura do cabeçalho, primeiro só com o ícone e, a partir de 960px, com texto.
- **Estado sem deslocar:** a contagem de quem espera fica sobre o ícone, e o aviso de perfil novo toma o lugar da seta do título.
- **Toque:** alvos de 44px, inclusive nas linhas do menu.

### Sessão compartilhada
- **Presença:** com alguém olhando, o ícone de Compartilhar vira um olho com a contagem por cima. O nome de quem entrou vem num aviso e no painel; nada muda de lugar.
- **Lateral:** "Compartilhadas comigo", acima do rodapé, com linhas de 44px: título e, em label quieta, dono e prazo. Some quando não há nenhuma.
- **Tela de quem acompanha:** faixa neutra com o olho e o texto "Só leitura", acima do terminal. Sem o acento: não há ação a tomar.

### Gravação de sessão
- **Faixa:** acima do terminal enquanto grava, na tela da dona e na de quem acompanha; neutra, com a câmera em vermelho e o texto "Gravando esta sessão". Não some, não pisca e não se fecha: só parar a tira. Só a dona tem o botão.
- **Câmera:** o mesmo ícone no cabeçalho, na lateral, na visão geral e nas configurações. Um círculo se confundiria com a sessão ativa.
- **Reprodutor:** a tela no tamanho gravado, com a letra ajustada à largura; embaixo, tocar, a posição e o tempo, e depois velocidade e "Pular o tempo parado". O verde-petróleo fica no botão de tocar e na barra.

### Session Row (lateral)
- **Estrutura:** ícone de status, nome em mono, tempo relativo em label quieta à direita; marcador verde-petróleo quando há saída não vista.
- **Altura:** 32px; agrupado por sandbox com cabeçalho recolhível.
- **Estados:** padrão, hover (Prateleira Selecionada), selecionado (Prateleira Selecionada + texto em peso 500), foco (anel verde-petróleo), encerrando (esmaecida, com indicador de progresso).
- **Encerrar:** um × irmão da linha, no lugar do horário ao passar o mouse, focar ou selecionar; no toque, sempre visível, com alvo de 44px. Alarme só com o mouse ou o foco nele.

### Busca (lateral e paleta "Ir para")
- **Campo:** no topo da lateral, com uma só linha de filtros de 24px (44px no toque) logo abaixo: "Espera você", com a contagem, e o menu dos demais, que mostra os ligados. Filtro ligado usa Prateleira Selecionada e peso 500, sem acento.
- **Trecho encontrado:** fundo neutro translúcido e peso 600. O verde-petróleo não marca texto.
- **Motivo:** quando o que casou não está no nome, uma segunda linha em label quieta diz o campo e o trecho, em mono.
- **Paleta:** superfície flutuante no alto da tela, com linhas de 32px, estado com ícone e texto e destaque em tom.

### Overview Row (visão geral)
- **Estrutura:** linha de cabeçalho (status, nome, sandbox, tempo) e até 3 linhas de preview em mono, Tinta Quieta.
- **Separação:** divisores Fio de Cabelo, sem cartões.
- **Interação:** clicar ou Enter abre a sessão em modo foco.

### Terminal
- Escuro nos dois modos: os agentes escolhem cores para fundo escuro, e no claro elas ficavam ilegíveis.
- Ocupa toda a área restante; fundo e texto vêm dos tokens `--terminal-*`, cursor verde-petróleo.
- Área de soltar arquivos aparece só durante o arraste, com borda tracejada verde-petróleo e texto curto.

### Navigation
- Lateral de cerca de 256px no desktop; no tablet vira painel deslizante.
- Rodapé da lateral mostra o estado do Relay com ícone + texto.

## 6. Do's and Don'ts

### Do:
- **Do** manter linhas de lista em 32px e espaçamentos entre 4 e 16px; densidade é requisito.
- **Do** usar o verde-petróleo apenas para seleção, foco, ação principal e "saída nova".
- **Do** acompanhar todo status com ícone de forma distinta e texto.
- **Do** usar mono para tudo que vem da máquina.
- **Do** derivar toda cor dos tokens e validar contraste AA em claro e escuro.

### Don't:
- **Don't** parecer **template de dashboard SaaS**: nada de cards de métricas grandes, gradientes ou gráficos decorativos.
- **Don't** parecer **painel corporativo pesado**: nada de cinza sem hierarquia ou menus enormes.
- **Don't** cair no **neon hacker**: nada de verde sobre preto ou efeitos de "terminal de filme".
- **Don't** parecer **brinquedo de IA**: nada de brilhos, ícones de estrela ou faísca, ou o roxo genérico de produto de IA.
- **Don't** usar `#000` ou `#fff`; os neutros são sempre levemente frios.
- **Don't** usar laranja/terracota: é a cor do Claude Code, e a plataforma não veste a marca de nenhum client.
- **Don't** usar bordas laterais coloridas como destaque de item, cartões aninhados ou modais como primeira opção.
- **Don't** animar mais do que mudanças de estado (150–250ms, ease-out).
