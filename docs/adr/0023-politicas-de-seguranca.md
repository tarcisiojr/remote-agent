# 0023 — Regras de segurança da organização, que o time só restringe

- **Status:** Aceito
- **Data:** 2026-12-22

## Contexto

O agente publica com a conta de quem é dono da sandbox. Se essa conta pode publicar no branch padrão, o agente também pode, e até aqui só o servidor de código o impedia, quando alguém o configurava. Docker e preview valiam para a instalação inteira: um time que lida com dados sensíveis não tinha como dispensá-los só para ele.

Cada regra nova dessas pede as mesmas respostas: quem decide, o que vale quando dois níveis discordam, o que muda para quem já usa e como saber depois quem afrouxou.

## Decisão

- **Uma regra tem três origens:** o padrão da instalação, a escolha da organização e a do time. A organização escolhe qualquer valor; o time só fecha mais, e o que ele abriria não tem efeito. A pessoa não muda nenhuma. A API devolve cada valor com a origem.
- **Um só cálculo** junta os níveis: `EffectiveRules`, uma função pura. A tela, o proxy de git, os webhooks e a autorização perguntam a ela. Um teste percorre os campos da política e falha se uma regra nova ficar fora do cálculo, ou se o time conseguir abrir alguma.
- **O padrão é o mais restrito que ainda serve.** Numa instalação nova, nenhuma sandbox publica direto no branch padrão. **Atualizar não muda quem já usa:** a migração grava essa proteção como desligada onde já há pessoas, e cabe à organização ligá-la.
- **Quem recusa o push é o proxy de git**, antes de a credencial sair, para qualquer agente e qualquer servidor de código. O branch padrão é perguntado ao servidor com a conta da sandbox e lembrado por 5 minutos.
- **Na dúvida, recusa.** Se há branch protegido e a plataforma não consegue ler o push, as regras ou o nome do branch padrão, o push não segue, e a mensagem diz o que fazer. Um nome vencido no cache não é usado.
- **Criar o branch padrão de um repositório vazio é permitido:** é o primeiro push, e não há MR possível sem ele. Apagar conta como mudar.
- **As opções de push** (`git push -o`) são recusadas nas tarefas, e a organização pode liberá-las. Continuam recusadas onde há branch protegido, porque uma delas manda o servidor aceitar o MR sozinho, e com a conta do time ([ADR 0022](0022-contas-de-codigo-do-time.md)), porque o MR sairia sem dizer quem o pediu. Isso substitui o trecho do [ADR 0019](0019-autoria-do-agente-no-git.md) que as tinha como regra fixa.
- **Docker e preview podem ser desligados** pela organização ou pelo time. Sem Docker, não se cria sandbox de um blueprint com ele, nem se usa uma reserva assim. As que existem continuam, inclusive ao retomar: tirar o Docker de um ambiente em uso perderia trabalho. Cada sandbox guarda se nasceu com Docker, porque o blueprint pode mudar depois: refazer o ambiente de uma que nasceu sem ele segue a regra de criar. O preview para também nas abas abertas, em até 30 segundos: as conexões longas são conferidas de novo nesse intervalo e, na dúvida, fechadas.
- **Uma mudança feita sobre regras que já não são as que se viu é recusada** (409), se quem muda disser o que viu (`revision`). Sem isso, o último a salvar desfaria em silêncio o que outro fechou.
- **A auditoria diz de quanto para quanto**, regra por regra, e marca com `(afrouxou)` o que ficou mais aberto. Um teste percorre os campos da política e falha se uma regra nova não disser como se compara.
- **O que não é opção**, porque desligar quebraria a garantia das outras: o token do servidor de código não entra na sandbox, o push só vai ao repositório dela, a plataforma não aceita MRs, e o texto do agente nunca é executado como ação rápida.

## Alternativas consideradas

- **Deixar a proteção só com o servidor de código:** ele continua sendo a barreira mais forte, e o guia o recomenda. Mas depende de cada repositório estar configurado, e a conta de um maintainer costuma passar por ela.
- **Hook de git na sandbox:** o agente é dono do ambiente e pode tirá-lo.
- **Ligar a proteção também para quem já usa:** quem publica direto no branch padrão descobriria pela falha, numa atualização que não pediu.
- **Deixar passar quando o servidor não responde:** bastaria um token sem leitura do projeto para a regra deixar de valer.
- **Uma lista das opções de push perigosas:** o GitLab aceita o nome escrito de vários jeitos, e sempre faltaria um.
- **Suspender as sandboxes com Docker quando a regra muda:** interromperia trabalho em curso. Quem precisar disso pode apagá-las.

## Consequências

- Onde o branch padrão é protegido, o token da conta precisa ler o projeto pela API. No GitLab, um token só com `write_repository` deixa de publicar em branches que já existem.
- Um repositório cujo fluxo é publicar direto no branch padrão precisa que a organização desligue a proteção.
- A regra alcança o que passa pela plataforma. Quem guarda outra credencial na sandbox e chega ao servidor direto não passa por ela: veja o [guia](../operations/politicas-de-seguranca.md#o-que-as-regras-não-fazem).
- Uma regra nova entra na política, no cálculo com origem e na comparação da auditoria.
