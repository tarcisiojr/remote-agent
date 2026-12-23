# 0021 — Compartilhar uma sessão em níveis, a começar por só ver

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

O terminal de uma sessão tem o login do agente, as contas de git e as variáveis do dono. Por isso só ele entra ([ADR 0011](0011-times-e-autorizacao-central.md)). Para tirar uma dúvida ou revisar junto, restava mostrar a tela por fora da plataforma, sem prazo nem registro.

Quem digita num terminal tem um shell: "deixar ajudar" e "emprestar a conta" são a mesma coisa. Ver, opinar e digitar são riscos de ordens diferentes, e não graus de uma permissão só.

## Decisão

- **Quatro níveis, entregues em separado:** acompanhar (só ver), sugerir (o texto só chega ao agente se o dono aceitar), passar adiante (a outra pessoa continua numa sandbox dela) e conduzir (digitar). **Quando esta decisão foi tomada, só o primeiro existia;** sugerir veio depois, no [ADR 0025](0025-sugerir-na-sessao.md), e passar adiante, no [ADR 0027](0027-passar-adiante.md), e conduzir, no [ADR 0034](0034-conduzir-a-sessao.md). Conduzir ficou por último, desligado por padrão, porque é o único que empresta a conta do dono.
- **O convite é do dono, de uma sessão, para uma pessoa e com prazo.** Convidar o time cria um convite para cada pessoa que está nele na hora. Quem entra depois não vê: senão, bastaria a quem cuida do time se incluir. Não há link público; o endereço só abre para quem foi convidado.
- **Uma rota própria, e não a do terminal com um "só leitura".** `GET /shared-sessions/{id}/terminal` recebe o id do convite, e a sandbox e a sessão saem dele. Nenhuma rota que existia passou a aceitar outra pessoa.
- **Só ver é imposto em três camadas.** O control plane não repassa o que o navegador envia; o canal do Relay para quem acompanha só tem um sentido; e o `agentd` anexa ao tmux como cliente só de leitura, que não muda o tamanho da tela. A primeira e a segunda são a barreira: o `agentd` roda na sandbox do dono.
- **O convite acaba com o motivo dele.** Além do prazo e do botão, encerram o acesso: sair do time ou o time ser apagado, bloquear uma das duas pessoas, a política apertar, a sessão acabar e a sandbox suspender ou ser apagada. A tela aberta fecha na hora. Uma conferência a cada 15 segundos cobre o resto, como o fim do login.
- **O convite é da conversa, e não do nome da sessão.** O nome se repete quando uma sessão acaba e outra abre. O convite guarda quando a dele nasceu e só abre essa; sem a sandbox conectada para confirmar, não abre.
- **O administrador só vê a sessão se o dono o convidar pelo nome.** O papel não abre nada, e o convite ao time não o alcança, mesmo que ele seja do time: senão, o dono abriria a sessão a quem administra sem perceber. Por isso o convite guarda se foi pelo nome. Quem passa a administrar mantém o convite nominal e perde o que veio pelo time. A regra está numa função só, `canBeGuest`, em `authz.go`. Quem audita não é convidado: já não opera sessão nenhuma.
- **A política tem três opções:** se dá para convidar (ligado), se dá para convidar quem não divide um time com o dono (desligado) e o prazo máximo (1 dia). A organização define, e o time só restringe o que é dele.
- **Acompanhar não conta como uso.** Quem está vendo não segura a suspensão por ociosidade nem impede os avisos ao dono, mesmo reconectando.

## Alternativas consideradas

- **Link com um token, para quem o tiver:** encaminhado, abriria a sessão a quem o dono não escolheu, e a auditoria não diria a quem.
- **O mesmo terminal com um parâmetro de só leitura:** um erro nele daria um shell. Com rota e canal separados, o erro dá uma tela que não abre.
- **Só `attach-session -r` do tmux:** ele ainda muda o tamanho da tela do dono e aceita alguns comandos, e o processo roda onde o agente alcança.
- **Convite que vale para o time como ele estiver:** mais prático para times que mudam, mas dá a quem cuida do time o poder de entrar.
- **Mandar imagens ou texto da tela, em vez do terminal:** perde cor e fidelidade e pede outro protocolo.

## Consequências

- **O que aparece na tela é visto**, inclusive um segredo impresso ou um código de login. A tela avisa ao convidar e quando o agente pede login. Encerrar o acesso não desfaz o que a pessoa já viu ou gravou: se um segredo apareceu, troque-o.
- Sandboxes criadas antes deste recurso têm um `agentd` que não o conhece, e a tela diz isso. É preciso criar outra: retomar não troca a imagem.
- Quem acompanha vê a sessão no tamanho da tela do dono. Numa tela menor, a letra diminui até um limite, e depois a área rola.
- A presença e as conexões de quem acompanha ficam na memória do control plane, que roda com uma réplica só. Reiniciá-lo derruba quem está vendo, e a tela reconecta sozinha.
- Anexos, mudanças e preview continuam só do dono. Cada um seria um canal a mais, com permissão própria. As mudanças e os anexos vieram depois, no [ADR 0042](0042-mudancas-e-anexos-no-convite.md), e o preview, no [ADR 0050](0050-preview-no-convite.md).
- Quem administra e também desenvolve precisa ser convidado pelo nome: o convite ao time não basta.
