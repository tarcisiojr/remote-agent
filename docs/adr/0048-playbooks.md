# 0048 — Playbooks: pedidos prontos, em versão fixa na automação

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

As pessoas repetem os mesmos pedidos aos agentes, copiando o texto de um lugar para outro. Instruções e skills não resolvem: dizem como o agente trabalha **sempre**, e o que falta é um pedido que alguém escolhe fazer **agora**, com uma parte que muda a cada vez.

Um pedido pronto também roda sozinho, em gatilhos e agendamentos, com a conta do dono. Quem edita o texto pode ser outra pessoa, e o que preenche os campos pode vir de uma issue que qualquer um escreve.

## Decisão

- **Um playbook é mais um item dos perfis**, com os níveis, as permissões, as versões e a auditoria que já existem. Ele não vai para as sandboxes: só vale quando alguém o escolhe.
- **O conteúdo são texto em Markdown e campos `{{campo}}`** de dois tipos, texto e escolha. Repositório, blueprint e agente são sugestões, e nenhuma dá permissão.
- **O servidor monta o texto final**, a pessoa o lê e pode mudá-lo, e é aquele texto que segue. Ele chega ao agente pelo caminho do pedido inicial, igual para qualquer agente.
- **Na automação, o playbook fica preso a uma versão**, com uma cópia do conteúdo. Uma versão nova só vale quando o dono do gatilho a aceita, vendo a diferença. Apagar o original não quebra nada.
- **Só o dono escolhe o playbook e a versão**, porque é a conta dele que age. Quem mais pode editar o gatilho muda os valores dos campos ou volta às instruções soltas.
- **O que vem do evento é informação, não instrução.** No lugar do campo entra só uma referência. O valor vai no fim da mensagem, entre marcas que o próprio texto não consegue fechar, cortado e sem caracteres invisíveis. Cada parte do evento vai uma vez, e as três dividem um teto em bytes: a mensagem cabe na linha de comando da sessão, e quem escreve a issue não decide se ela cabe.
- **O playbook de um time só vale no que é dele.** Levado para outro time, ou para fora de um, o texto apareceria a quem não é do time. O servidor recusa, também quando um agendamento muda de time.
- **O pedido guardado com a sandbox sai do banco antes de a sessão abrir**, e volta se ela não abrir. Duas sessões ao mesmo tempo não o recebem.
- **A contagem é um total.** Quem usou não fica registrado, nem na auditoria.
- **Um token de API só mexe nos playbooks da própria pessoa**, e não manda um pedido ao abrir uma sandbox ou sessão.
- **A organização pode proibir os pessoais** e limitar quantos cada perfil guarda; o time pode manter a proibição.

## Alternativas consideradas

- **Tabela e tela próprias:** repetiriam níveis, versões, autorização e restauração dos perfis.
- **Gatilho sempre na versão mais nova:** menos trabalho, mas quem edita o playbook do time passaria a agir com a conta do dono de cada gatilho, sem ele ver.
- **Pôr o valor do evento no lugar do campo:** o texto ficaria mais natural, e uma issue escreveria no meio das instruções.
- **Montar o texto no navegador:** a tela mostraria uma coisa e a automação poderia enviar outra.
- **Contar os usos por pessoa:** ajudaria a achar quem usa, e viraria medida de pessoas.
- **Criar os exemplos na instalação:** cada organização teria de apagar o que não pediu.

## Consequências

- Corrigir um playbook não corrige os gatilhos que o usam: cada dono precisa aceitar a versão nova. A tela mostra onde ele está em uso.
- As marcas em volta do texto de terceiros orientam o modelo, não o obrigam. Quem limita o que ele faz continua sendo a sandbox, a rede e as permissões da conta.
- O revisor de código não recebe os campos do evento, só o aviso de que faltam.
- Se a plataforma cair entre retirar o pedido guardado e abrir a sessão, ele se perde: melhor escolher de novo do que rodar duas vezes.
- Um agente que não recebe mensagem ao abrir recusa o playbook e pede para colar o texto no terminal.
- A restauração de um backup apaga o pedido guardado com cada sandbox: ele pode já ter sido usado depois da cópia.
