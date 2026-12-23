# 0055 — Quem conduz, com o dono ausente ou o Relay de versão anterior

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O [ADR 0034](0034-conduzir-a-sessao.md) só deixa conduzir uma sessão com o dono presente, e media a presença pela conexão: o Relay confere que o navegador dele responde. Uma aba esquecida aberta responde por horas, e quem conduz seguia com as contas do dono sem ninguém por perto para retomar.

Durante uma atualização, o control plane novo pode falar com um Relay de versão anterior, que não conhece este recurso. A plataforma lia isso como uma sandbox antiga e mandava criar outra, o que não resolvia nada.

## Decisão

**Dono presente é quem usa a plataforma.**

- O sinal é o do tempo sem uso do login ([login](../operations/login.md)): clique, tecla, toque ou rolagem na interface, no máximo uma vez por minuto. Nada novo é coletado.
- **Conta só o login que está com esta sessão aberta.** Usar a plataforma em outro computador não mostra que há alguém diante desta tela. Dar o controle conta como o primeiro sinal.
- **O prazo é uma regra**, `sharing.driveIdleSeconds`: 5 minutos de fábrica, de 3 a 15, e 3 no perfil Restrito. O time só o diminui. Não há como desligá-lo.
- **No último minuto, a tela pergunta "Você ainda está aí?"**. Ela fica até a pessoa escolher, e qualquer uso da interface já renova o prazo: fechá-la nesse instante tiraria os botões de quem chega a eles pelo teclado. Tira o foco do terminal e não o devolve, nem se o controle acabar com ela aberta: a tecla da resposta não pode virar uma tecla da sessão, que retomaria o controle ou enviaria a linha que a outra pessoa deixou.
- **Quem corta é o control plane**, com a tela do dono aberta ou não. Quem conduzia volta a só ver, com o motivo na tela, e a auditoria registra `dono ausente`.
- **Sem saber do dono, ninguém digita.** Cada tecla confere até quando ele foi dado como presente. Passado esse instante, o control plane lê o uso de novo, em até 2 segundos; se não consegue, fecha a conexão de quem conduz. O controle continua, e a pessoa volta quando der para conferir e o dono estiver presente.

**O Relay diz se sabe conduzir.** Ele manda `relayDrives` junto do estado das sandboxes. Sem esse campo, dar o controle responde 409 `platform_updating`, e assumir devolve a pessoa à tela de só ver. Nos dois casos, a tela pede para tentar em alguns minutos. O convite e o controle já dado continuam.

## Alternativas consideradas

- **Contar só as teclas no terminal:** a tecla do dono retoma o controle. Quem lê e rola a tela pareceria ausente.
- **Contar o foco ou a visibilidade da aba:** uma aba esquecida à frente continua visível e com foco.
- **Contar qualquer login da pessoa:** quem saiu do escritório e abriu o celular manteria o controle na tela que ficou.
- **Cortar sem perguntar:** quem acompanha com atenção, sem tocar em nada, perderia quem conduz no meio do trabalho.
- **Deixar a organização desligar o prazo:** voltaria a conta emprestada sem ninguém por perto, que é o que o ADR 0034 recusa.
- **Comparar números de versão do Relay:** obriga a manter uma tabela. O Relay dizer o que sabe fazer basta.

## Consequências

- Quem só olha a tela responde à pergunta a cada poucos minutos.
- O sinal sai no máximo uma vez por minuto, e o último uso é enviado ao fim dele. O controle pode durar até um minuto além do prazo, contado do último uso de verdade.
- Um script no navegador do dono pode imitar o uso. O prazo protege do esquecimento, e não de quem já controla aquele navegador.
- As instalações que já deixam dar o controle passam a ter o prazo de 5 minutos ao atualizar.
