# 03 — Fluxos

## A) Sessão interativa

```mermaid
sequenceDiagram
    autonumber
    actor Dev
    participant UI as Web UI
    participant BFF
    participant SS as Session Service
    participant PV as Provisioner
    participant SBX as Sandbox (agentd)
    participant RL as Relay
    participant CC as Context Composer
    participant CB as Credential Broker

    Dev->>UI: Nova sessão (blueprint, repo, client)
    UI->>BFF: POST /v1/sessions
    BFF->>SS: cria sessão (requested)
    SS->>PV: claim/criação de sandbox
    PV-->>SBX: sobe a partir do warm pool ou do zero
    SBX->>RL: troca a credencial por um token e conecta (TLS, saída)
    RL->>SS: sandbox pronta (ready)
    SS->>CC: monta o contexto
    CC-->>SBX: pacote de contexto
    SS->>CB: token git de curta duração
    CB-->>SBX: regra registrada no Credential Injector
    SBX->>SBX: clone via egress proxy, inicia o client no tmux
    UI->>RL: WebSocket do terminal
    RL->>SBX: PTY (fluxo bidirecional)
    Dev->>SBX: /login com a conta corporativa (fluxo OAuth do provedor)
```

O login do client acontece **dentro da sessão**, pelo fluxo do próprio provedor. A credencial fica no PVC `~/.agent-login` do usuário; a plataforma não a armazena. Do login do Claude Code, o `agentd` lê só os ids da conta e da organização e os põe na configuração da sandbox. Ver [04 — Segurança](04-seguranca.md#credenciais-e-licenças).

### Acompanhar a sessão de outra pessoa

```mermaid
sequenceDiagram
    actor Dono
    actor Convidado
    participant CP as Control plane
    participant RL as Relay
    participant SBX as agentd (tmux)

    Dono->>CP: convida para uma sessão, com prazo
    CP->>CP: confere dono, política e times; grava e audita
    Convidado->>CP: abre a tela pelo id do convite
    CP->>CP: confere tudo de novo e registra quem está vendo
    CP->>RL: abre o canal de ver a sessão
    RL->>SBX: watch_terminal
    SBX-->>Convidado: tela e tamanho, num sentido só
    Dono->>CP: para de compartilhar
    CP--xConvidado: fecha a tela, com o motivo
```

O que o convidado envia para no control plane. O registro vem antes da última conferência: um convite encerrado entre as duas não deixa tela aberta. Os níveis e o que encerra o acesso estão no [ADR 0021](../adr/0021-compartilhar-sessao.md).

Ler as mudanças e baixar um anexo seguem o mesmo caminho: cada leitura é registrada como uma tela aberta, é conferida antes de começar e de novo com a resposta pronta, e cai quando o acesso acaba ([ADR 0042](../adr/0042-mudancas-e-anexos-no-convite.md)).

### Sugerir numa sessão compartilhada

```mermaid
sequenceDiagram
    actor Convidado
    actor Dono
    participant CP as Control plane
    participant SBX as agentd (tmux)

    Convidado->>CP: escreve uma sugestão
    CP->>CP: confere o convite, os limites e o texto; grava a linha final
    CP-->>Dono: aviso, sem o texto
    Dono->>CP: aceita, com o resumo do que leu
    CP->>CP: reserva a sugestão e confere o convite de novo
    CP->>SBX: suggest_input, pelo Relay
    alt agente parado, à espera de uma instrução
        SBX->>SBX: cola, confere de novo e tecla Enter
        SBX-->>CP: enviada, sem o Enter ou não se sabe
    else trabalhando, perguntando ou desconhecido
        SBX-->>CP: recusa, sem digitar nada
        CP->>CP: a sugestão volta a esperar
    end
    CP-->>Dono: o que houve
    CP-->>Convidado: a resposta, na próxima consulta
```

A reserva vem antes da sandbox, para dois aceites não digitarem duas vezes. Uma entrega sem resposta fica como "não se sabe" e não é repetida. O porquê está no [ADR 0025](../adr/0025-sugerir-na-sessao.md).

### Dar o controle da sessão

```mermaid
sequenceDiagram
    actor Dono
    actor Convidado
    participant CP as Control plane
    participant RL as Relay
    participant SBX as agentd (tmux)

    Dono->>CP: dá o controle a quem está vendo, com prazo
    CP->>CP: confere política, time, presença dos dois; grava e audita
    Convidado->>CP: assume, pelo id do convite
    CP->>RL: abre o canal de conduzir
    RL->>RL: confere que o dono está na sessão
    RL->>SBX: drive_terminal, com o nome de quem conduz
    loop cada tecla
        Convidado->>CP: tecla
        CP->>CP: ainda no controle? grava a primeira
        CP->>SBX: tecla, pelo Relay
    end
    Dono->>RL: digita
    RL--xCP: corta quem conduz, com o motivo
    RL->>SBX: só então, a tecla do dono
    CP--xConvidado: volta a só ver
```

O controle é conferido a cada tecla, e quem corta espera a que está passando. O control plane também o encerra se o dono passa um tempo sem usar a plataforma; no último minuto, a tela pergunta se ele está ali. O porquê está no [ADR 0034](../adr/0034-conduzir-a-sessao.md) e no [ADR 0055](../adr/0055-dono-ausente-e-relay-antigo.md).

## B) Webhook → tarefa → MR

```mermaid
sequenceDiagram
    autonumber
    participant GL as GitLab
    participant WI as Webhook Ingress
    participant TE as Trigger Engine
    participant SS as Session Service
    participant SBX as Sandbox (agentd + client)
    participant MCP as Platform MCP
    actor Dev

    GL->>WI: issue recebe a label "agent"
    WI->>WI: verifica assinatura e remetente
    WI->>TE: evento normalizado
    TE->>SS: cria sessão em modo tarefa (regra casou)
    SS->>SBX: provisiona, injeta contexto e credencial de API
    SBX->>SBX: agente trabalha (headless)
    SBX->>MCP: open_merge_request
    MCP->>GL: cria MR como draft
    GL-->>Dev: notificação
    Dev->>GL: comenta "ajuste X"
    GL->>WI: webhook do comentário
    WI->>TE: evento
    TE->>SS: retoma a sessão com o comentário como prompt
    Dev->>GL: aprova e faz o merge
```

Em modo tarefa não há humano para fazer login, então a sessão usa uma credencial de API (API key, Bedrock ou Vertex) da empresa ou do usuário, entregue pelo Credential Injector. O token do agente no GitLab **não** tem permissão de merge.

### Pelo quadro do git

Com um quadro ligado ao gatilho, o cartão substitui a label e mostra o andamento ([guia](../operations/trabalhar-pelo-quadro.md), [ADR 0018](../adr/0018-trabalhar-pelo-quadro.md)):

```mermaid
stateDiagram-v2
    [*] --> Fila: a pessoa põe o cartão
    Fila --> Trabalhando: o agente começa
    Trabalhando --> Esperando: pergunta com ask_human
    Esperando --> Trabalhando: comentário
    Trabalhando --> Revisão: abre o MR ou PR
    Revisão --> Trabalhando: comentário
    Revisão --> Concluída: merge
    Trabalhando --> Concluída: a pessoa conclui
    Trabalhando --> Falhou
    Concluída --> Trabalhando: comentário ou cartão de volta
    Falhou --> Trabalhando: comentário ou cartão de volta
    Concluída --> [*]
```

O GitLab avisa cada movimento pelo webhook; o GitHub é consultado cerca de uma vez por minuto. O movimento que a plataforma ainda deve fica no banco e é repetido até dar certo, sem parar a tarefa.

### Tarefas agendadas

O relógio também aciona o agente: em **Configurações → Automação**, a pessoa escreve o que fazer e escolhe a periodicidade (ou uma expressão cron) e o fuso.

- Todas as execuções de um agendamento usam a mesma sandbox, a mesma sessão e a mesma conversa. Sandbox suspensa é retomada; apagada, é recriada.
- Cada MR sai de um branch com a data da execução. Se o anterior, sobre o mesmo assunto, ainda estiver aberto, o agente é orientado a continuar nele.
- Se a tela do agente mudou no último minuto, a execução é pulada e o motivo aparece na lista.
- O que venceu com a plataforma desligada roda uma vez só, quando ela volta.
- Há no mínimo 15 minutos entre as execuções e no máximo 30 agendamentos por pessoa.

## C) Revisão

O dev revisa o trabalho por dois caminhos, que se complementam:

1. **No GitLab/GitHub:** MR com diff, pipeline e comentários. O dono do gatilho escolhe o que chega ao agente: só comentários com uma marca (`/agent`, `@agente`...), todo comentário da tarefa (o padrão, menos os que começam com `@alguém`) ou toda issue e todo comentário, com o agente decidindo se responde. Em todos os casos, só conta quem pode acionar o gatilho. Cada issue tem uma tarefa, uma sandbox e uma sessão só. Se a sessão terminou, ela é reaberta com o mesmo nome e a mesma conversa; se a sandbox foi apagada, outra é criada e o agente recomeça com a issue e o comentário. Os textos publicados pela plataforma levam uma marca invisível (`<!-- remote-agents -->`), para o agente não responder a si mesmo, e cada tarefa aceita um número limitado de comentários por hora (30 por padrão). Quando o MR é aceito, a tarefa fica concluída: a sandbox é suspensa após alguns minutos sem atividade e apagada depois de 7 dias sem uso; o administrador ajusta esses tempos. Se ele for fechado sem merge, o agente é avisado e responde na issue. Um comentário novo retoma a tarefa em qualquer dos casos. Ao começar, a plataforma comenta na issue com o link da sessão, que também vai na descrição do MR. O link pede login e só abre para quem é dono da sandbox, mas num repositório aberto ele mostra a todos o endereço da plataforma.
2. **Na plataforma:** timeline da sessão (o que o agente fez e por quê), diff ao vivo, preview da aplicação rodando na sandbox e terminal para intervir.

### A que a sessão está ligada

O nome da sessão, no cabeçalho, abre os vínculos e a atividade da sandbox.

- **Vínculo** é genérico: tipo (issue, mudança, alerta, agendamento, documento ou link), ferramenta, referência, título, endereço e estado. A origem sai da tarefa que abriu a sandbox; MRs e PRs abertos pela plataforma entram sozinhos; o agente registra o resto (um cartão do Jira, um documento) com a ferramenta `add_link`.
- **Estado** do MR ou PR muda quando o webhook do repositório avisa o merge ou o fechamento. Sem gatilho no repositório, ele continua como estava.
- **Atividade** é a auditoria da sandbox e das tarefas dela.

Cada sandbox tem um **título**, que aparece nas listas no lugar do ID. Ele nasce da issue, do alerta ou do agendamento; numa sandbox aberta à mão, o agente dá um com `set_title` quando entende o trabalho. O que uma pessoa escolhe o agente não troca. Sem título, aparece o nome do repositório.

Uma integração nova só precisa chamar `Service.AddLink`; a interface mostra o nome da ferramenta como veio.

## D) Ciclo de vida da sessão

```mermaid
stateDiagram-v2
    [*] --> requested
    requested --> provisioning
    provisioning --> booting
    provisioning --> failed
    booting --> ready
    booting --> failed
    ready --> running
    running --> idle: sem atividade
    idle --> running: atividade
    idle --> suspended: timeout de ociosidade
    suspended --> resuming: usuário ou webhook
    resuming --> running
    running --> failed: removida por fora
    failed --> resuming: usuário ou webhook
    running --> terminating: encerrar
    idle --> terminating: encerrar
    suspended --> terminating: expiração
    terminating --> terminated: push WIP (se ativado) + snapshot do PVC
    failed --> [*]
    terminated --> [*]
```

Regras:

- **Suspensão** libera CPU e memória, mas mantém os PVCs. A retomada recria a sandbox e reanexa os volumes.
- **Antes de suspender ou encerrar**, o `agentd` pode enviar o trabalho não commitado a um branch `agent/wip/<sandbox>`. Fica desligado por padrão, porque publicaria arquivos inacabados em repositórios públicos; a pessoa ativa ao criar a sandbox.
- Os prazos para suspender e apagar são da organização, e cada time pode encurtá-los ([ADR 0014](../adr/0014-economia-de-recursos.md)). Um agente num comando silencioso não está ocioso.
- **Antes de apagar uma suspensa esquecida**, a plataforma avisa o dono com a data, 7 dias antes ou mais. Com trabalho não enviado, ou sem saber se há, ela não apaga.
- **Sandbox removida por fora** (um `docker rm`, um StatefulSet apagado): a plataforma confere as que estão sem conexão há 2 minutos (`CP_LOST_AFTER`) e, ao iniciar, todas. São duas conferências seguidas antes de mudar o estado, e Docker ou Kubernetes fora do ar não muda nada. A que foi só parada vira suspensa. Se todas as ligadas somem de uma vez, com os volumes, e só restam as criadas depois do primeiro sumiço, nenhuma é dada como perdida: é mais provável que a plataforma esteja ligada a outro Docker ou cluster, e o administrador é avisado pela auditoria e pela rotina que falha.
- **Recuperar é retomar**, e quem pede é a pessoa ou um gatilho, nunca a plataforma sozinha. Se não dá para saber se o volume é o original, só a pessoa, que pode conferi-lo. O ambiente é refeito sobre os volumes que ficaram, com a imagem e os recursos atuais do blueprint e as mesmas regras de criar. O blueprint não é copiado de novo por cima do workspace, e o que foi instalado fora dos volumes se perde.
- **Sem o volume do workspace**, ela não é refeita: o volume nasceria vazio e pareceria trabalho perdido em silêncio. A pessoa vê o motivo e pode apagá-la. O volume que o Docker cria vazio no lugar dele nasce marcado, e não passa pelo original nem se a plataforma cair antes de apagá-lo. Pela mesma razão, nenhuma cópia (salvar como blueprint, duplicar, trocar de blueprint) parte de um volume que não existe.
