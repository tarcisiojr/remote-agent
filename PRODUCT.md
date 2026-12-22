# Product

## Register

product

## Users

Desenvolvedores de equipes que hospedam a própria plataforma e operam agentes de código (começando pelo Claude Code) em ambientes remotos, sem ambiente de desenvolvimento na própria máquina. O dispositivo principal é o desktop; tablet também precisa ser plenamente utilizável. Trabalham em várias sessões em paralelo: abrem uma sessão, acompanham o agente, intervêm no terminal, anexam contexto (arquivos, imagens, prints) e validam o resultado por MR no GitLab ou PR no GitHub e pela própria plataforma. O trabalho é longo e focado, então a interface acompanha horas de uso contínuo.

## Product Purpose

Remote Agents provisiona ambientes remotos a partir de blueprints e transmite as sessões dos agentes para o navegador. Existe para que o dev trabalhe com agentes de qualquer dispositivo, sem instalar nada, num ambiente seguro dentro da rede de quem hospeda a plataforma.

Sucesso é o dev **não sentir falta de nada do que tinha rodando o agente na própria máquina**: terminal completo, colar e anexar imagens e arquivos, várias sessões, atalhos de teclado, retomada sem perda de trabalho. É uma ferramenta de produtividade antes de tudo.

## Brand Personality

Precisa, calma, confiável. A interface sai do caminho: o trabalho do agente e o terminal são o centro, e a moldura em volta é silenciosa. A voz é direta e técnica, sem entusiasmo artificial; mensagens de erro dizem o que aconteceu e o que fazer.

## Anti-references

- Template de dashboard SaaS: cards de métricas grandes, gradientes, gráficos decorativos.
- Painel corporativo pesado: cara de ERP ou portal interno, cinza sem hierarquia, menus enormes.
- Neon hacker: verde sobre preto, efeitos de "terminal de filme".
- Brinquedo de IA: brilhos, ícones de estrela ou faísca, o roxo genérico de produto de IA.

## Design Principles

1. **Paridade com o local.** Tudo que o dev faz rodando o agente na máquina dele precisa existir aqui (colar imagem, anexar arquivo, atalhos, várias sessões). Perder uma capacidade é um bug, não uma limitação aceitável.
2. **O trabalho é o protagonista.** Terminal e saída do agente ocupam o máximo da tela; navegação, status e ações ficam na periferia, presentes mas quietos.
3. **Densidade equilibrada.** Informação suficiente na tela para trabalhar sem rolar à toa, sem chegar ao aperto. Vale para desktop e tablet: espaçamento contido, componentes compactos, hierarquia clara.
4. **Teclado primeiro.** Tudo operável sem mouse, com atalhos para as ações frequentes (trocar de sessão, nova sessão, focar o terminal).
5. **Estado sempre legível.** O dev precisa saber a qualquer momento se a sessão está conectada, ocupada, esperando ele ou com erro, sem depender só de cor.

## Accessibility & Inclusion

- WCAG 2.1 AA.
- Navegação completa por teclado, com foco visível e atalhos documentados.
- Status nunca comunicado só por cor (ícone e texto acompanham).
- Respeitar `prefers-reduced-motion`.
- Temas instalados pelo administrador precisam passar na checagem de contraste AA.
