# 0011 — Times e autorização num ponto só

- **Status:** Aceito
- **Data:** 2026-12-21

## Contexto

Havia dois papéis (`admin` e `dev`) e um dono por recurso, conferidos em cerca de quinze pontos do código. Equipes não tinham como ver o trabalho umas das outras, e o administrador entrava em qualquer sandbox, inclusive no terminal, que carrega a conta e os segredos do dono.

## Decisão

- **Uma organização por instalação.** Ela tem nome e regras, numa linha só; as outras tabelas não ganham `org_id`.
- **Papéis da organização:** `admin`, `auditor` e `dev`. **Do time:** `maintainer` e `member`. Uma pessoa pode estar em vários times.
- **O time é opcional no recurso.** Sandbox, gatilho, agendamento, blueprint salvo e nota ganham `team_id`, nulo quando são pessoais. O dono continua existindo, e a credencial usada é sempre a dele.
- **O administrador não entra na sandbox dos outros.** Vê que ela existe, suspende e apaga. Terminal, anexos, mudanças e preview são só do dono, também dentro do time.
- **Um arquivo decide** (`internal/controlplane/authz.go`). As regras são dados: cada ação lista as relações que a liberam (dono, membro, maintainer, administrador). As consultas ao banco usam o alcance calculado das mesmas regras, e a API devolve em `can` o que cada pessoa pode fazer, para a interface não repetir a decisão.
- **As regras ajustáveis se herdam por restrição.** A organização define, e o time só pode restringir. A primeira é `maintainersEdit`: se os maintainers alteram e apagam o que é do time.
- **O banco garante o vínculo.** A chave estrangeira do recurso aponta para o par time e dono em `team_members`: quem sai do time leva os recursos de volta, sem código que possa esquecer disso. A exceção é o blueprint, cujo dono é texto; o serviço cuida dele.

## Alternativas consideradas

- **Várias organizações por instalação:** toda tabela e toda consulta passariam a carregar a organização, sem quem precise disso hoje.
- **Motor de políticas externo (OPA, Casbin):** mais um serviço ou linguagem para uma tabela de cerca de trinta linhas.
- **Row-level security no Postgres:** espalharia as regras entre SQL e Go, e o que não passa pelo banco (terminal, preview) ficaria de fora.

## Consequências

- Uma ação nova exige uma linha na tabela e outra na matriz de testes; sem regra, é negada.
- Um maintainer pode mudar as instruções de um gatilho que roda com a conta de outra pessoa. É o que permite cuidar da automação do time; quem não aceita o risco desliga `maintainersEdit`. O segredo e a lista de quem aciona continuam só com o dono.
- O suporte a um dev deixa de passar pelo terminal dele. Compartilhar uma sessão, com consentimento, é trabalho futuro.
- Grupos do SSO ainda não alimentam os times: os membros são geridos na plataforma.
