# Segundo fator

Além da senha, a pessoa informa um código que muda a cada 30 segundos num aplicativo do celular. Vale para as contas com senha da própria plataforma. Quem entra por um provedor usa o segundo fator de lá, e a plataforma pode [exigi-lo](#exigir-do-provedor-sso).

## Ligar o seu

1. Em **Configurações → Senha e segundo fator**, escolha **Ligar segundo fator** e confirme a senha.
2. No aplicativo de códigos, leia o QR code, ou digite a chave. Serve qualquer aplicativo de TOTP: Google Authenticator, Aegis, 1Password, Bitwarden e outros. O QR code é desenhado no seu navegador, sem serviço externo.
3. Digite o código que o aplicativo mostrar. Só então ele passa a valer.
4. Guarde os **10 códigos de recuperação** fora do celular. Eles aparecem uma vez, e cada um entra uma vez no lugar do código.

Ao ligar ou trocar, os seus outros navegadores saem da conta. Os [tokens de API](../development/api-tokens.md) e as contas de chat ligadas continuam, a não ser que você marque para cortá-los: faça isso se outra pessoa pode ter usado a sua senha.

Na mesma tela, com a senha e um código, você troca de aplicativo, gera outros códigos de recuperação (os de antes param) e desliga. Cada mudança vai para a auditoria e avisa você no Google Chat, se você ligou os avisos em **Configurações → Avisos**. Os avisos também chegam quando quem administra zera o seu segundo fator ou gera uma senha nova para a sua conta.

## Exigir de todos, ou de quem administra

Em **Configurações → Segurança**, em **Login no navegador**, a regra **Segundo fator de quem entra com senha** (`login.secondFactor`):

| Valor | De quem exige |
|---|---|
| `optional` (de fábrica) | De ninguém: cada pessoa decide |
| `admins` | De quem administra a plataforma |
| `everyone` (perfil Restrito) | De todas as contas com senha |

**Ligue o seu antes.** A plataforma recusa a mudança de quem passaria a exigir de si mesmo um segundo fator que ainda não tem.

Quando a regra passa a exigir, para quem ainda não tem:

| O quê | O que acontece |
|---|---|
| Logins abertos | Param na hora. Terminais e previews abertos fecham em até 30 segundos; o que roda nas sandboxes continua |
| Próximo login | A senha certa leva só a ligar o segundo fator. Nada mais da plataforma abre antes |
| Tokens de API | Param, sem ser apagados, e voltam quando a pessoa ligar |
| Gatilhos e agendamentos | Continuam: não dependem de login |

Vale também para quem vira administrador com a regra em `admins`, e para quem já teve um segundo fator e o desligou: só conta o que a pessoa tem agora.

**Com o login por senha desligado,** uma conta com senha não tem onde ligar o segundo fator, e os tokens dela ficam parados. Crie os tokens com a conta que entra pelo provedor, ou religue o login por senha enquanto a pessoa liga o dela.

> **Antes de exigir, saiba o limite:** no primeiro login depois da mudança, quem liga o segundo fator prova só a senha. Se a senha de alguém já vazou, quem a tem pode ligar o próprio aplicativo primeiro. Peça que as pessoas liguem antes, ou gere senhas novas para as contas em dúvida. A pessoa é avisada quando ele é ligado.

## Perdeu o celular

- **Com um código de recuperação:** no login, escolha **Perdi o celular: usar um código de recuperação**. Depois, em **Senha e segundo fator**, escolha **Trocar de aplicativo**, também com um código de recuperação.
- **Sem os códigos:** quem administra zera o seu em **Configurações → Acesso**. Antes, deve confirmar por outro canal que o pedido é seu. Você sai de todos os navegadores, é avisado e entra só com a senha, ou liga outro se a organização exigir.
- **Se só essa pessoa administra:** um comando no servidor da instalação zera o segundo fator. Ele precisa do acesso de quem opera a instalação, e não tem rota na API:

```bash
# Docker Compose, em deploy/compose
docker compose exec controlplane /app second-factor-reset ana@example.com

# Kubernetes
kubectl -n ra-control exec deploy/controlplane -- /app second-factor-reset ana@example.com
```

O comando não muda a senha nem para a plataforma, também com a [reserva](alta-disponibilidade.md) ligada. Durante uma atualização, ele pode cair no pod novo, que o recusa sem alterar nada: espere ela terminar. Na auditoria, aparece como `person.second_factor_reset`, feito pela plataforma "pelo servidor".

## Exigir do provedor (SSO)

A plataforma não pede um segundo código a quem entra por um provedor. Ela pode recusar o login se o ID token, assinado por ele, não disser que houve segundo fator:

| Campo | O que é | Exemplos |
|---|---|---|
| `acr` | O nível do login, como o provedor o nomeia | `phr` no Okta, o nível que você definir no Keycloak |
| `amr` | Os métodos usados, da [RFC 8176](https://www.rfc-editor.org/rfc/rfc8176): uma lista, ou um texto só | `mfa`, `otp`, `hwk` |

De cada campo preenchido, o token precisa trazer ao menos um dos valores, escrito igual. Vazios, nada é exigido.

- **Provedores cadastrados:** em **Configurações → Acesso**, edite o provedor em **Exigir segundo fator do provedor**. O Google não informa esses campos: exija a verificação em duas etapas no painel dele.
- **SSO da instalação:** `CP_OIDC_REQUIRE_ACR` e `CP_OIDC_REQUIRE_AMR`, em `deploy/compose/.env`, ou `oidc.requireACR` e `oidc.requireAMR` no `values.yaml`, com os valores separados por vírgula.

**Teste antes de sair da sua conta.** Se o valor não for o que o provedor manda, ninguém mais entra por ele. Entre em outra janela: quem é recusado vê o que fazer, e o log do control plane mostra o `acr` e o `amr` como vieram, com o tamanho limitado.

A exigência vale a partir do próximo login. Para cobrá-la de quem já entrou, [encerre os logins](login.md#encerrar-os-logins-de-alguém) ou encurte a validade.

## Tentativas e limites

- Um código aceito não serve de novo. O relógio do celular pode estar até 30 segundos adiantado ou atrasado.
- Depois da senha certa, há 5 minutos e 5 tentativas para informar o código, ou 15 minutos para ligar o segundo fator. Passou disso, comece pela senha.
- Uma conta aceita 10 códigos errados por hora e 30 por dia. Só quem já acertou a senha gasta essas tentativas, então um estranho não tranca a conta de ninguém. Quando elas acabam, um código de recuperação ainda entra. Um código certo, do aplicativo ou de recuperação, zera as duas contas.
- **No 5º código errado em uma hora, a pessoa é avisada**, e a auditoria registra `login.second_factor_errors`: quem chegou ali sabe a senha dela. Há outro aviso quando o limite do dia acaba. Se não foi você, troque a senha.
- Um cofre fora do ar não gasta tentativas. Até ele voltar, só um código de recuperação entra.
- Antes de a senha estar certa, a resposta não diz se a conta existe nem se tem segundo fator.

## Backup

O pacote leva o segundo fator de cada pessoa, com a chave cifrada como os outros segredos. A restauração apaga os códigos de recuperação, porque um já usado voltaria a valer: cada pessoa gera outros. Quem ligou ou trocou o segundo fator depois da cópia volta ao de antes, e pode precisar que alguém o zere.

O porquê do desenho está no [ADR 0057](../adr/0057-segundo-fator.md).
