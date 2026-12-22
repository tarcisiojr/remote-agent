# 0012 — Várias contas de código por pessoa

- **Status:** Aceito; ampliado pela [ADR 0022](0022-contas-de-codigo-do-time.md), com as contas de time
- **Data:** 2026-12-22

## Contexto

Cada pessoa tinha no máximo uma conta do GitLab e uma do GitHub. Quem trabalha com duas organizações, com um servidor próprio além do público ou com uma conta pessoal e uma do trabalho precisava trocar o token a cada mudança, e os gatilhos já criados passavam a agir com a conta errada.

## Decisão

- **A conta vira um recurso da pessoa** (`git_connections`), com nome, servidor, usuário, alcance e padrão. O banco guarda a descrição; o cofre, só o token, num caminho do ID da conta. O token não volta por nenhuma rota.
- **Um lugar só escolhe a conta** (`PickConnection`), nesta ordem: a do recurso; a de alcance mais específico para o repositório; a padrão do servidor, ou a única. Na dúvida, recusa e pede a escolha. A interface pergunta à plataforma (`GET /connections/match`) em vez de repetir a regra.
- **A identidade não muda sozinha.** Sandbox, gatilho e agendamento guardam a conta com que nasceram. O que nasceu antes de haver uma fica com a do primeiro uso. Se ela for apagada, eles param e pedem outra, mesmo que haja uma só sobrando.
- **Trocar o token mantém a conta e quem a usa.** Se o token novo é de outro usuário ou servidor, a API responde 409 até a pessoa confirmar.
- **Um token só vai ao endereço para o qual foi informado.** Mudar o endereço exige informar o token de novo.
- **O alcance é preferência, não permissão.** O que a conta pode fazer é o que o token dela permite, dentro das [listas de repositórios](0017-repositorios-permitidos.md), que vieram depois.
- **As contas antigas são importadas** quando o control plane inicia. A importação pode ser interrompida e repetida, e continua em segundo plano se o cofre não responder. Enquanto ela não termina, o que não tem conta escolhida espera: agir com uma conta recém-conectada trocaria a identidade. Se a conta importada já virou de outro usuário ou servidor, o token antigo é descartado, com registro na auditoria.

## Alternativas consideradas

- **Escolher a conta em cada uso:** mais uma pergunta para quem tem uma conta só, e o agente não teria a quem perguntar.
- **Usar outra conta do mesmo servidor quando a escolhida some:** o agente passaria a comentar e publicar com outra identidade sem ninguém pedir.
- **`ON DELETE SET NULL` no vínculo:** apagaria a diferença entre "nunca teve conta" e "a conta foi apagada", e a regra automática escolheria outra.
- **Guardar tudo no cofre, como antes:** listar e escolher exigiria ler tokens que não vão ser usados, e nada garantiria nomes únicos.

## Consequências

- Só o dono vê e troca a conta de um recurso, e a troca vai para a auditoria. O maintainer continua sem emprestar a conta dos outros.
- Quem comanda um gatilho pelo servidor é o usuário da conta do gatilho, e não o de outra conta do dono.
- Uma sandbox criada sem conta para o servidor continua sem passar o git pela plataforma, porque retomá-la não refaz o ambiente: conectada a conta, é preciso criar outra.
- O clone em cache que acelera as sandboxes novas é separado por pessoa, repositório e blueprint, e não por conta: a sandbox pode partir de uma cópia que outra conta da mesma pessoa leu. As duas são dela, e buscar ou publicar usa sempre a conta da sandbox. Quem precisar separar isso terá de pôr a conta na chave do cache.
- Uma versão anterior da plataforma não lê as contas no formato novo: voltar atrás exige o backup de antes da atualização.
- As rotas `/integrations/*` deixam de existir; no lugar, `/connections`.
- Contas de time, com um robô, e a troca do token pessoal por GitHub App ou OAuth cabem no mesmo modelo, mas não fazem parte desta decisão.
