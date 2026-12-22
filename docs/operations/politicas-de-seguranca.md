# Políticas de segurança

O que os agentes podem fazer é decidido pela organização. Cada time pode fechar mais, nunca abrir, e ninguém muda as regras só para si.

## As regras

| Regra | Campo em `policy` | Valores | Instalação nova | Quem já usava |
|---|---|---|---|---|
| Não publicar direto no branch padrão | `git.protectDefault` | `off`, `tasks`, `all` | `all` | `off` |
| Outros branches protegidos | `git.protected` | até 50 nomes, como `release/1.0` ou `release/*` | nenhum | nenhum |
| Recusar as opções de `git push -o` | `git.pushOptions` | `off`, `tasks`, `all` | `tasks` | `tasks` |
| Criar sandboxes com Docker | `sandbox.docker` | `true`, `false` | `true` | `true` |
| Abrir no navegador as portas da sandbox | `sandbox.preview` | `true`, `false` | `true` | `true` |

`tasks` são as sandboxes abertas por gatilho ou agendamento; `all`, todas, inclusive as que a pessoa abre.

O campo ausente herda: no time, da organização; na organização, o padrão de instalação nova da tabela. Os branches do time se somam aos da organização.

**Ao atualizar uma instalação que já tem pessoas, nada muda.** Para proteger o branch padrão, a organização precisa ligar a regra.

## Onde mudar

Só o administrador muda, pelo navegador: a API recusa tokens nessas rotas. Os campos vão em `PUT /api/v1/organization` e `PUT /api/v1/teams/{id}` ([API REST](../development/api-rest.md)). `GET /api/v1/policy?teamId=…` mostra o que vale e de onde veio cada valor.

Envie também a `revision` que você leu. Se outra pessoa mudou as regras nesse meio-tempo, a resposta é 409 e nada é gravado.

## Branches protegidos

O push é recusado antes de sair da plataforma, e o agente lê o motivo no próprio git:

```text
a organização não deixa publicar direto em main; envie para outro branch e abra o MR com open_merge_request
```

- `*` vale por qualquer trecho, com barras inclusive: `release/*` cobre `release/2026/01`. Maiúsculas não contam.
- Apagar um branch protegido também é recusado.
- Num repositório vazio, o primeiro push cria o branch padrão normalmente.
- Os branches da lista seguem o nível do branch padrão; se ele está em `off`, a lista vale em todas as sandboxes.
- Se a plataforma não consegue confirmar qual é o branch padrão, o push é recusado. Ela lembra a resposta por 5 minutos: depois de trocar o branch padrão no servidor, espere esse tempo.

### O que o token precisa

Para saber qual é o branch padrão, a plataforma lê o projeto pela API do servidor, com o token da conta. A permissão mínima:

| Servidor | Publicar com o branch padrão protegido | Abrir MR ou PR também |
|---|---|---|
| GitLab | `read_api` e `write_repository` | `api`, que já inclui os outros dois |
| GitHub, token clássico | `repo` | `repo` |
| GitHub, token fine-grained | **Metadata** (leitura) e **Contents** (escrita) | mais **Pull requests** (escrita) |

No GitLab, `write_repository` sozinho não acessa a API: com ele, o push num branch que já existe é recusado com "confira em Configurações se o token da conta permite a leitura do projeto". No GitHub, mudar arquivos do Actions pede também o escopo `workflow`, ou **Workflows** (escrita) no fine-grained.

## Opções de push

Com `git push -o merge_request.create`, o GitLab abre um MR sem passar pela plataforma, e outra opção o aceita sozinho quando o CI passa. Por isso, onde a regra vale, só `ci.skip` é aceito.

Com `git.pushOptions` em `off`, o agente de uma tarefa pode abrir um MR que não nasce em rascunho, sem a identificação da plataforma. Onde há branch protegido, as opções continuam recusadas, seja qual for o valor.

## Docker e preview

**Docker desligado:** não se cria sandbox de um blueprint com Docker, nem se troca uma sandbox para ele, e as de reserva com Docker são apagadas. As que já existem continuam com o delas, inclusive ao retomar; para encerrar o uso, apague-as.

**Preview desligado:** nenhum link novo abre, e as abas abertas param em até 30 segundos. O agente deixa de receber a instrução de oferecer o endereço nas próximas sandboxes e, se o pedir, lê o motivo da recusa.

Nos dois casos, ligar no time não reabre o que a organização desligou.

## Auditoria

Procure `organization.update` e `team.update`. O detalhe diz o que mudou, e o que ficou mais aberto leva `(afrouxou)`:

```text
Web: git.protectDefault de all para herdado (afrouxou); sandbox.docker de herdado para false
```

Os pushes, recusados ou não, estão em `git.push`.

## O que as regras não fazem

- **Não substituem a proteção de branch do servidor de código.** Ligue as duas: a de lá vale também para as pessoas e para o que não passa pela plataforma.
- **Não alcançam outra credencial.** Se alguém salva um token do servidor de código como variável e a rede deixa a sandbox chegar a ele, o push vai direto. Para impedir, tire o servidor de **Configurações → Rede**: o git que passa pela plataforma continua funcionando.
- **Não julgam o conteúdo.** Um MR do agente continua precisando da revisão de uma pessoa.

## O que não se desliga

| Proteção | Por quê |
|---|---|
| O token do servidor de código não entra na sandbox | O agente poderia levá-lo para fora |
| O push só vai ao repositório da sandbox | A conta da pessoa alcança muitos outros |
| A plataforma não aceita MRs, nem oferece isso ao agente | É a revisão de uma pessoa que separa o trabalho do agente da produção |
| O texto do agente não é executado como ação rápida do GitLab | Um `/approve` escrito por ele valeria como o da pessoa |

O porquê do desenho está no [ADR 0023](../adr/0023-politicas-de-seguranca.md).
