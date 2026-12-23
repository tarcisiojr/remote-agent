# Repositórios liberados

Quem conecta uma conta de código entrega à plataforma tudo o que o acesso dela alcança. As listas de repositórios dizem em quais deles os agentes podem trabalhar.

## As três listas

| Lista | Onde fica | Quem muda |
|---|---|---|
| Da organização | **Configurações → Times → Organização** | Administrador |
| Do time | **Configurações → Times**, dentro do time | Administrador |
| Da conta | **Configurações → Contas de código**, botão **Repositórios** | O dono da conta |
| Da [conta do time](contas-de-time.md) | **Configurações → Times**, dentro do time, botão **Repositórios** | Maintainer do time ou administrador |

Cada uma é **todos** ou **só estes**, e o repositório precisa passar em todas as que valem para ele. Um time não libera o que a organização recusa. Quem está em dois times segue a lista do time em que pôs a sandbox, o gatilho ou o agendamento; sem time, valem a da organização e a da conta.

Tudo começa em **todos**, menos a conta do time, que começa sem nenhum repositório. **Só estes** com a lista vazia não libera nenhum repositório.

## O que escrever

Cada entrada é um repositório ou um grupo, com o servidor na frente:

- `github.com/acme/api` libera só esse repositório;
- `gitlab.example.com/acme` libera tudo o que está dentro de `acme`, inclusive os subgrupos, mas não `acme-interno`;
- `git.example.com:8443/acme` leva a porta quando ela não é a padrão;
- `https://gitlab/acme` leva o `https://` quando o nome do servidor não tem ponto, para não ser lido como um grupo.

Na lista de uma conta, o servidor pode faltar: `acme/api` é do servidor dela.

Maiúsculas não fazem diferença, e não há curinga. Escolha pela busca, que usa o token da conta, ou digite o endereço. No GitLab, o token precisa do escopo `api` ou `read_api` para a busca funcionar; sem ele, digite.

## O que acontece ao tirar um repositório

Vale no próximo uso, e nada é apagado. Antes de salvar, a tela mostra o que é afetado: os nomes, na sua conta; só as quantidades, no time e na organização. Se outra pessoa mudou a lista enquanto você a editava, nada é gravado: a tela mostra a que está valendo, para você mudar de novo.

| O que já existe | O que muda |
|---|---|
| Sandbox | Continua abrindo, com o trabalho dela. A abertura de MR é recusada, e o clone, o fetch e o push também, quando [passam pela plataforma](#o-que-a-lista-não-faz). A mensagem diz qual lista recusou |
| Gatilho | Aparece como parado, com o motivo. O evento que chegar fica no histórico como não tratado |
| Agendamento | Aparece como parado, e a execução não começa |
| Tarefa esperando uma vaga | Falha com o motivo quando chega a vez, sem retomar a sandbox |
| Sandboxes de reserva | São descartadas |
| Cópia do repositório que acelera as próximas sandboxes | Não é mais usada. Se a organização ou todas as contas da pessoa naquele servidor recusam, é apagada na primeira limpeza depois de 1 hora sem uso; se só o time recusa, depois de 14 dias sem uso, porque ela é da pessoa e serve também fora do time |
| Blueprint salvo | Continua com o código que já tinha: veja abaixo |

Pôr o repositório de volta faz a sandbox, o gatilho e o agendamento voltarem a funcionar, sem recriar nada. Não são refeitos o evento recebido enquanto o gatilho estava parado nem a tarefa que falhou ao fim da espera.

## O que a lista não faz

- **Não fecha a rede.** O git de dentro da sandbox passa pela plataforma quando ela tem um repositório e o dono tem uma conta de código no servidor dele, e só para esse servidor. Ali valem as listas da organização e do time, também para ler outro repositório público. Nos outros casos (sandbox sem repositório, dono sem conta naquele servidor ou outro servidor), o git vai direto, e as listas não o alcançam.
- **O acesso direto depende só de Configurações → Rede.** Para impedi-lo, tire o servidor de lá, ou deixe-o fora da [lista do blueprint](rede.md#restringir-um-blueprint): o git que passa pela plataforma continua funcionando.
- **A lista da conta não limita a leitura pública**, porque ela é feita sem a conta. Quem limita são as da organização e do time.
- **Não apaga cópias que alguém já fez.** Um blueprint salvo por uma pessoa não guarda de qual repositório veio: tirar o repositório impede salvar outros e duplicar o que o agente preparou para ele, mas não recolhe os que existem. Apague-os em **Configurações → Blueprints**.
- **Não acompanha mudança de nome.** A entrada é o endereço. Depois que um repositório muda de nome ou de grupo, o endereço novo só vale se estiver na lista. Quem usa o antigo segue passando pela entrada antiga, e o servidor pode redirecionar para o novo: ao renomear, corrija ou tire a entrada antiga.

Veja [Segurança](../architecture/04-seguranca.md#credenciais-t3).

## Dependências do mesmo servidor

Com **só estes** na organização ou no time, uma dependência pública que o git da sandbox busca pela plataforma, no mesmo servidor, também precisa estar na lista, ou a leitura é recusada com o motivo. Por exemplo, para trabalhar em `gitlab.example.com/acme/api`, que usa `gitlab.example.com/comum/lib`, libere os dois.

## Quando algo é recusado

| A mensagem diz que | Quem resolve |
|---|---|
| a organização não deixa os agentes trabalharem no repositório | O administrador, na lista da organização |
| o time não deixa | O administrador, na lista do time |
| a conta de código não está liberada | O dono da conta, no botão **Repositórios** |
| a conta do time não está liberada | Um maintainer do time ou o administrador, no botão **Repositórios** dela |

Na auditoria, procure `organization.repositories`, `team.repositories`, `connection.update` e `team.connection_update`.
