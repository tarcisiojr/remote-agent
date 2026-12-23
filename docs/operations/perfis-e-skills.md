# Perfis e skills

O que os agentes devem saber antes de começar, escrito uma vez e entregue em cada sandbox. Fica em **Configurações → Perfis e skills**. O porquê do desenho está no [ADR 0016](../adr/0016-perfis-e-skills.md).

- **Instruções:** texto que entra em todas as sessões. Escreva o que você repete em todo pedido, em até 16.000 caracteres.
- **[Servidor MCP](servidores-mcp.md):** ferramentas de fora, com a credencial guardada na plataforma.
- **Skill:** um passo a passo que o agente abre só quando a tarefa pede. Ele vê o nome e a descrição; o resto, quando for usar.
- **Playbook:** um pedido pronto, que não entra em sessão nenhuma até alguém o escolher. Tem [guia próprio](playbooks.md).

## Quem escreve e quem recebe

| Perfil | Quem lê | Quem muda | Vai para |
|---|---|---|---|
| Organização | todos | administrador | todas as sandboxes |
| Time | membros do time e administrador | administrador e, com a regra "Maintainers agem no que é dos colegas de time", os maintainers | sandboxes criadas naquele time |
| Seu perfil | só você | só você | suas sandboxes, inclusive as dos seus gatilhos e agendamentos |

O administrador não lê o seu perfil. A auditoria mostra a ele que você o mudou, sem dizer o que há nele.

Numa tarefa aberta por gatilho, valem o perfil do dono do gatilho e o do time dela. Quem comentou na issue não acrescenta nada.

## Exemplo completo

O time **Web** quer que os agentes revisem toda migração de banco do mesmo jeito.

**1. A maintainer escreve as instruções do time.** Em Configurações → Perfis e skills, ela escolhe **Time Web** em "Perfil", depois **Escrever**:

```markdown
- Escreva commits e comentários em português.
- Antes de abrir um MR, rode os testes e diga no texto o que não foi testado.
```

**2. Ela cria a skill.** Em **Nova skill**, o editor já abre com um exemplo:

```markdown
---
name: revisar-migracao
description: Revisa uma migração de banco antes do MR. Use quando a mudança criar ou alterar um arquivo de migração.
---

1. Confira se a migração só vai para frente e tem valor padrão para as colunas novas.
2. Procure operações que travam a tabela, como criar índice sem CONCURRENTLY.
3. Rode a migração num banco vazio e num com dados.
4. Liste no MR o que encontrou e como voltar atrás.
```

A `description` é o que faz o agente abrir a skill: diga nela **quando** usar. O `name` tem letras minúsculas, números e hífens.

**3. Ana confere antes.** Em "O que o agente vai receber", ela escolhe o time Web e o blueprint. A lista mostra cada parte, de onde vem e o que fica de fora, e abaixo está o texto exato.

**4. Ana cria a sandbox no time Web.** Em "Quem vê", escolhe **Time Web**. Ao pedir "crie a coluna `cancelado_em` em `pedidos`", o agente acha a skill sozinho. No Claude Code, dá para chamá-la com `/revisar-migracao`.

**5. A skill muda.** Nas sandboxes já abertas aparece **Há perfil novo**. Ana escolhe **Aplicar perfil novo** quando for uma boa hora; as sessões abertas depois disso já começam com ele. Uma sandbox suspensa o recebe ao ser retomada.

Clicar no nome da sessão mostra o que aquela sandbox recebeu.

## Quando duas partes discordam

A ordem é organização, time, pessoa e, por último, o blueprint. O agente recebe as partes nessa ordem, com a origem de cada uma, e a orientação de seguir a que vem antes. **É uma orientação, não uma trava:** um modelo pode errar ou ser convencido do contrário. O que não pode acontecer de jeito nenhum se resolve com a rede da sandbox, as permissões da conta de código e a proteção de branch.

Entre skills de mesmo nome, só a de cima chega ao agente. As outras aparecem como "escondida pela da organização" ou "escondida pela do time".

As skills do repositório e as que você pôs na sandbox à mão continuam onde estão; a plataforma não mexe nelas. Se uma tiver o mesmo nome de uma do perfil, o agente usa a do perfil.

## Dispensar, desligar e voltar atrás

- **Usar nos meus agentes**, numa skill do time ou da organização: desligue para não recebê-la. Vale só para você. Não aparece nas **obrigatórias**.
- **Ligada**: quem cuida do perfil a desliga para todos, sem apagar.
- **Histórico**: as últimas 20 versões, com autor, data, hash e conteúdo. **Voltar a esta versão** cria uma versão nova com o texto antigo.
- **Excluir** apaga também o histórico. A auditoria guarda o hash do que havia.

Se alguém salvar enquanto você edita, a plataforma não passa por cima: avisa e deixa você ver a versão nova.

## Importar uma skill

**Importar** aceita um `.zip` ou `.tar.gz` de até 8 MB com uma skill, com o `SKILL.md` na raiz ou numa pasta só. Nada é gravado antes de você conferir os arquivos e salvar. Se já houver uma com o mesmo nome no perfil, ela ganha uma versão nova.

São recusados: caminhos que saem da pasta, links, um segundo `SKILL.md` em outra pasta, arquivos que não sejam texto ou de um tipo fora da lista (`.md`, `.txt`, `.json`, `.yaml` e parecidos), nomes começados por ponto, caracteres invisíveis, texto com cara de credencial e pacotes que passem dos limites depois de abertos.

> Leia uma skill de fora antes de salvar, inclusive os arquivos de apoio. O agente a segue com a sua conta e as suas variáveis. A tela mostra o texto puro, sem formatar, para nada ficar escondido.

Não escreva senhas nem tokens num perfil: o texto vai para todas as sandboxes de quem o recebe. Use [Variáveis de ambiente](../architecture/04-seguranca.md#credenciais-t3).

## Regras (administrador)

Em **Organização**, "Regras da organização":

| Regra | Padrão | Faixa |
|---|---|---|
| Skills pessoais | ligadas | |
| Skills com scripts e comandos | desligadas | |
| Skills por perfil | 30 | 1 a 100 |
| Arquivos por skill | 50 | 1 a 200 |
| Tamanho de cada arquivo | 256 KB | 16 a 1024 KB |
| Tamanho de cada perfil | 1024 KB | 64 a 4096 KB |

Em cada time, o administrador pode desligar as duas primeiras; ligar o que a organização desligou, não.

**Scripts e comandos** são arquivos executáveis e as partes de um `SKILL.md` que fazem o agente rodar algo, ou dispensar a sua aprovação, sem ninguém pedir (`hooks`, `allowed-tools` e comandos embutidos em qualquer ponto do arquivo). Desligar a regra tira das próximas entregas as skills que já os tinham. Ela não impede que uma skill **peça** ao agente para rodar um comando: aí valem as permissões da sessão.

## Se a sandbox ficar sem o perfil

Ela espera até 10 segundos, sobe com o último perfil que recebeu e tenta de novo sozinha. O motivo aparece na atividade da sandbox e no painel da sessão, com **Tentar de novo**. A atividade recebe no máximo uma falha por hora de cada sandbox; o painel mostra sempre a última.

| Mensagem | O que fazer |
|---|---|
| "esta sandbox não tem a pasta das skills; crie outra" | Ela nasceu de uma imagem anterior a esta versão. As instruções chegaram; para ter as skills, crie outra. Um blueprint salvo sobre a imagem antiga precisa ser reconstruído |
| "falando com a plataforma" | O Relay não respondeu. Aguarde ou tente de novo |

## Por script

Com um [token de API](../development/api-tokens.md), dá para ler (`profile:read`) e mudar (`profile:write`) só o **seu** perfil. Os dois escopos nascem desmarcados. Os do time e da organização só mudam pela interface. As rotas estão em [API REST](../development/api-rest.md#perfis-e-skills).
