# 0011 — Times e autorização num ponto só

- **Status:** Aceito; ampliado pela [ADR 0023](0023-politicas-de-seguranca.md), com as regras que o time só restringe
- **Data:** 2026-12-21

## Contexto

Havia dois papéis (`admin` e `dev`) e um dono por recurso, conferidos em cerca de quinze pontos do código. Equipes não tinham como ver o trabalho umas das outras, e o administrador entrava em qualquer sandbox, inclusive no terminal, que carrega a conta e os segredos do dono.

## Decisão

- **Uma organização por instalação.** Ela tem nome e regras, numa linha só; as outras tabelas não ganham `org_id`.
- **Papéis da organização:** `admin`, `auditor` e `dev`. **Do time:** `maintainer` e `member`. Uma pessoa pode estar em vários times.
- **O time é opcional no recurso.** Sandbox, gatilho, agendamento, blueprint salvo e nota ganham `team_id`, nulo quando são pessoais. O dono continua existindo, e a credencial usada é sempre a dele.
- **O administrador não entra na sandbox dos outros.** Vê que ela existe, suspende e apaga. Terminal, anexos, mudanças e preview são só do dono, também dentro do time.
- **Um arquivo decide** (`internal/controlplane/authz.go`). As regras são dados: cada ação lista as relações que a liberam (dono, membro, maintainer, administrador). As consultas ao banco usam o alcance calculado das mesmas regras, e a API devolve em `can` o que cada pessoa pode fazer, para a interface não repetir a decisão.
- **As regras ajustáveis se herdam por restrição.** A organização define, e o time só pode restringir. A primeira é `maintainersEdit`, que nasce **desligada**: sem ela, o maintainer suspende e apaga o que é do time, mas não edita, não retoma e não executa.
- **O que decide onde a conta do dono é usada é só dele**, mesmo com a regra ligada: repositório, blueprint, permissões do agente e time de um agendamento, e quem aciona um gatilho.
- **O texto das sessões não sai pela auditoria.** Uma lista única diz que ações têm detalhe aberto; o das outras só o dono e quem agiu leem.
- **O banco garante o vínculo.** A chave estrangeira do recurso aponta para o par time e dono em `team_members`: quem sai do time leva os recursos de volta, sem código que possa esquecer disso. A exceção é o blueprint, cujo dono é texto; o serviço cuida dele.

## Alternativas consideradas

- **Várias organizações por instalação:** toda tabela e toda consulta passariam a carregar a organização, sem quem precise disso hoje.
- **Motor de políticas externo (OPA, Casbin):** mais um serviço ou linguagem para uma tabela de cerca de trinta linhas.
- **Row-level security no Postgres:** espalharia as regras entre SQL e Go, e o que não passa pelo banco (terminal, preview) ficaria de fora.

## Consequências

- Uma ação nova exige uma linha na tabela e outra na matriz de testes; sem regra, é negada.
- Quem liga `maintainersEdit` deixa os maintainers fazerem agentes agir com a conta de outra pessoa: eles escrevem as instruções de gatilhos e agendamentos, que rodam com o login, os tokens e as variáveis do dono. É o que permite cuidar da automação do time, e por isso é uma escolha, não o padrão.
- Quem edita um blueprint do time executa scripts nas sandboxes de quem o usa, com ou sem a regra: ela só diz se os maintainers estão entre os que editam.
- Sem a regra, a saída para um agendamento problemático de quem está ausente é apagá-lo; o maintainer não o pausa.
- O último administrador ativo não é rebaixado, nem pelo SSO. O provedor deixa de ter a palavra final nesse caso, e o desvio fica na auditoria e no log.
- O banco precisa ser PostgreSQL 15 ou mais novo, por causa do `ON DELETE SET NULL` só na coluna do time.
- O suporte a um dev deixa de passar pelo terminal dele. Compartilhar uma sessão, com consentimento, está no [ADR 0021](0021-compartilhar-sessao.md).
- Os membros são geridos na plataforma. Desde a [ADR 0053](0053-grupos-do-login-ligados-a-times.md), os grupos do provedor de login também podem dar e tirar times.
