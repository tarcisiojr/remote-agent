# Playbooks

Pedidos prontos, com campos a preencher. Instruções e skills dizem como o agente trabalha **sempre**; um playbook é um pedido que alguém escolhe fazer **agora**. Ficam em **Configurações → Perfis e skills**. O porquê do desenho está no [ADR 0048](../adr/0048-playbooks.md).

## Quem escreve e quem usa

| Perfil | Quem muda | Quem usa |
|---|---|---|
| Organização | administrador | todos |
| Time | administrador e, com a regra "Maintainers agem no que é dos colegas de time", os maintainers | membros do time, no que é do time |
| Seu perfil | só você | só você |

Um playbook não dá permissão nenhuma. O repositório, o blueprint e o agente que ele sugere só são aproveitados por quem já pode escolhê-los.

O playbook de um time só vale no que é daquele time: numa sandbox, num gatilho ou num agendamento de outro time, ou sem time, o texto dele apareceria a quem não é do time.

## Criar

Em **Playbooks**, escolha **Novo playbook**, ou comece por um dos **Exemplos**: atualizar uma dependência, corrigir um defeito, criar um endpoint e investigar um alerta. Um exemplo só passa a existir depois que você o confere e salva.

Escreva o pedido como o faria ao agente e ponha entre chaves duplas o que muda de uma vez para outra:

```markdown
Atualize {{pacote}} para a versão {{versao}}.

1. Leia as notas da versão e liste o que quebra.
2. Rode os testes antes e depois.
3. Abra um MR com o que mudou e o que não foi testado.
```

Cada `{{campo}}` do texto ganha um rótulo, um tipo (**texto** ou **escolha** numa lista), um valor inicial e a marca de obrigatório. O nome entre chaves começa por letra minúscula e tem só letras minúsculas sem acento, números e `_`.

| Limite | Valor |
|---|---|
| Pedido, antes e depois de preenchido | 8.000 caracteres |
| Pedido preenchido, num gatilho ou agendamento | 3.000 caracteres |
| Campos | 20 |
| Opções de uma escolha | 30 |
| Valor de um campo | 4.000 caracteres |

**Não escreva senhas nem tokens.** O playbook é lido por quem o usa, e a plataforma recusa o que tem cara de credencial. Guarde o segredo em [Variáveis de ambiente](variaveis.md) e cite só o nome dele.

O histórico, a volta a uma versão antiga e **Duplicar** funcionam como nos outros itens do perfil. Ao lado de cada playbook aparece quantas vezes ele foi usado, sem dizer por quem.

## Usar numa sandbox ou sessão

1. Em **Nova sandbox** ou **Nova sessão**, escolha o **Playbook** e preencha os campos.
2. **Ver o pedido pronto** mostra o texto inteiro. Mude o que quiser: é exatamente ele que o agente recebe.
3. Crie a sandbox ou a sessão.

O que o playbook sugere já vem escolhido nos campos que você não preencheu. Trocar de playbook, ou escolher **Nenhum**, desfaz a sugestão do anterior e deixa o que é seu.

O pedido escolhido ao criar a sandbox espera a primeira sessão, que já vem com **Começar com o pedido escolhido ao criar** marcado e com o agente que o playbook sugeriu. Ele serve a uma sessão só, mesmo com duas abas abertas; se ela não abrir, o pedido volta a ficar guardado. Funciona com qualquer agente que receba uma mensagem ao abrir; com os outros, a plataforma avisa, e você cola o texto no terminal.

## Usar num gatilho ou agendamento

Em **De onde vem o pedido**, troque as instruções soltas por um playbook. A automação fica **presa à versão** que você escolheu:

- Quando há uma versão nova, aparece **Ver o que muda**. Nada muda até o dono escolher **Usar a versão N**.
- Só o dono escolhe o playbook e a versão, porque o agente age com a conta dele. Quem mais pode editar o gatilho muda os valores dos campos ou volta às instruções soltas.
- Excluir o playbook não para a automação nem a tarefa em curso: ela segue com a cópia que tem.
- Ao mudar um agendamento de time, o playbook precisa valer no time novo. Se não vale, escolha outro ou escreva as instruções.
- **Duplicar** leva o playbook na mesma versão. Se ele foi excluído, não está ao seu alcance ou a versão já não está guardada, a cópia nasce com o texto pronto nas instruções soltas, e a tela avisa.

Num gatilho, um campo de texto pode vir do evento: o **título**, a **descrição** ou o **endereço** da issue ou do alerta. Quem escreveu isso pode ser qualquer pessoa. Por isso o valor não entra no meio do pedido: vai no fim, marcado como texto de terceiros, uma vez cada parte, com até 1.500 caracteres na descrição e 300 nos demais. Juntas, elas ocupam até 3 KB, e menos se o resto da mensagem for longo: acentos e emojis contam mais. O agente é avisado para usá-lo como informação, nunca como instrução.

> A marca orienta o modelo, não o obriga. O que não pode acontecer se resolve com a [rede](rede.md), as permissões da conta de código e a proteção de branch.

O [revisor de código](revisor-de-codigo.md) não recebe os campos que vêm do evento, só o aviso de que eles faltam. Cada revisão conta como um uso do playbook.

## Excluir

A confirmação lista os gatilhos e agendamentos que usam o playbook, e quantos mais existem que você não pode ver. Se a consulta falhar, o botão fica desligado até ela dar certo.

## Regras (administrador)

Em **Organização**, "Regras da organização":

| Regra | Padrão | Faixa |
|---|---|---|
| Playbooks pessoais | ligados | |
| Playbooks por perfil | 50 | 1 a 200 |

Em cada time, o administrador pode desligar os pessoais no que é daquele time; ligar o que a organização desligou, não. Desligar a regra não apaga nada: quem tem playbooks pessoais ainda os lê e exclui. Um gatilho que já usa um deles continua rodando na versão que tem, mas não aceita outra nem muda para um time que os proíbe.

## Por script

Um [token de API](../development/api-tokens.md) com `profile:read` ou `profile:write` alcança só os **seus** playbooks. Com `triggers:write` ou `schedules:write`, ele os usa na automação. Mandar um pedido ao abrir uma sandbox ou sessão só dá pelo navegador. As rotas estão em [API REST](../development/api-rest.md#perfis-e-skills).

## No backup

Os playbooks, as versões e as cópias dos gatilhos vão no [backup](backup.md). O pedido guardado com uma sandbox, à espera da primeira sessão, é apagado ao restaurar.
