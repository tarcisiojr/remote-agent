# Manutenção dos blueprints

Testar cada versão antes de ela valer e refazer a imagem de tempos em tempos. As duas vêm desligadas, por blueprint.

Em **Configurações → Blueprints**, abra um blueprint e veja o bloco **Manutenção**. O porquê das escolhas está no [ADR 0030](../adr/0030-manutencao-dos-blueprints.md).

## Testar antes de publicar

Com a opção ligada, cada versão salva abre uma sandbox de teste. Ela:

1. abre com a versão nova;
2. clona o **repositório do teste**, se houver um; num blueprint salvo, parte da cópia dele;
3. roda a preparação (`postStartCommand`);
4. roda os comandos de `checks`, na ordem, até o primeiro que falhar.

Se tudo passar, a versão vale para as próximas sandboxes. Se não, a anterior continua, e a tela diz o que falhou. A sandbox de teste é apagada nos dois casos.

Sem `checks`, o teste confere se a sandbox abre e se a preparação termina. Para conferir mais, inclua os comandos no `devcontainer.json`:

```jsonc
"customizations": {
  "remote-agents": {
    "checks": ["npm ci", "npm test"]
  }
}
```

São até 10 comandos, de até 500 caracteres cada, com 10 minutos ao todo. Eles rodam na pasta do repositório, sem root.

### A conta e a vaga

- **Quem salva empresta uma vaga** entre as próprias sandboxes. O teste só roda se sobrar uma, e sai se a pessoa precisar dela.
- **Sem lugar, o teste espera, e a versão não é reprovada.** Falta uma vaga da pessoa ou do [time](orcamento.md#limitar-quantas-ficam-ligadas), ou o time atingiu o [orçamento](orcamento.md#impedir-novas-sandboxes) que impede novas sandboxes. A tela diz o que ele espera. Depois de 24 horas, quem fez o blueprint e quem empresta a conta são avisados, uma vez. Ele começa sozinho, e dá para cancelar.
- **Com o limite de uma sandbox ligada, por pessoa ou no time, o teste nunca abre:** ele só usa uma vaga além da que deixa livre. O bloco **Manutenção** avisa. Aumente o limite para 2 ou mais, ou desligue o teste.
- **O repositório é lido com uma conta de código pessoal**, de quem o escolheu. A de um time não serve. Se outra pessoa salva uma versão, o teste usa a conta dela, e falha se ela não alcança o repositório. A tela mostra antes qual repositório será lido, e o teste lê só ele, mesmo que alguém o troque depois.
- **Assumir com a minha conta** troca quem empresta. Quem edita o blueprint pode assumir, sempre com uma conta própria.
- O teste só lê aquele repositório: o envio é recusado.
- **A internet é a do blueprint:** se ele tem uma [lista de destinos](rede.md), o teste só chega a eles, e falha se um comando precisar de outro.

### O que o teste não cobre

Ele não recebe as [variáveis de ambiente](variaveis.md), de pessoas ou de times, o login dos agentes nem os perfis de ninguém. Um pacote privado que dependa de uma variável não será instalado, e o teste falha. Uma sandbox num tamanho menor que o do blueprint também pode falhar onde o teste passou.

### Quem vê o quê

| | Quem usa o blueprint | Quem o edita |
|---|---|---|
| Se é testado, quando é atualizado, os comandos e o resultado de cada rodada | Sim | Sim |
| O repositório do teste e a saída dos comandos | Não | Sim |
| Ligar, testar ou atualizar agora, cancelar e assumir | Não | Sim, só pelo navegador |

A saída e o log da construção passam por um filtro de formatos conhecidos de segredo, mas não escreva um comando que mostre um.

## Atualizar automaticamente

Refaz a imagem com os pacotes e as correções mais recentes, usando os mesmos arquivos. Precisa do teste ligado e de um Dockerfile em vigor: uma imagem pronta não tem o que refazer.

1. Ligue **Atualizar automaticamente**. A atualização passa a usar **a sua** conta de código e uma vaga sua, mesmo quando outra pessoa edita o blueprint.
2. Escolha **quando**: no máximo uma vez por dia. O padrão é domingo, às 3h, no seu fuso. Uma manutenção roda por vez em toda a plataforma, então ela pode começar depois.
3. Se quiser, ligue **Atualizar também quando surgir uma correção para uma falha de segurança**. Valem as falhas da própria imagem com correção publicada, a partir da gravidade que a organização impede; se ela só avisa, as críticas. No máximo uma por semana.

Cada atualização cria uma versão assinada por **Plataforma**, que só vale depois de construída, verificada e testada. As sandboxes abertas continuam como estão. **Atualizar agora** faz o mesmo na hora, com a sua conta.

- **O que está fixado não muda.** `FROM imagem@sha256:…` e `pacote=1.2.3` continuam iguais. Se uma falha continua depois de refazer, a plataforma avisa uma vez, e o Dockerfile precisa mudar.
- **Desligar vale na hora:** desligar, assumir ou trocar o repositório ou a conta cancela a atualização em curso.
- **Sem lugar para o teste, ela é pulada,** com o motivo em **Últimas rodadas**: o time atingiu o orçamento que impede novas sandboxes, ou o limite é de uma ligada. Não conta como falha, nem para a manutenção. Uma correção de segurança pulada assim é feita quando houver lugar.
- **Uma edição passa na frente:** salvar cancela a atualização em curso. Enquanto a última versão de alguém não vale, por falha ou por estar impedida, nada é refeito: corrija-a, ou salve de novo os arquivos da que vale.

### Quando ela para

O bloco **Manutenção** diz por quê, e a lista de blueprints marca **Manutenção pausada**.

| Motivo | O que fazer |
|---|---|
| Outra pessoa mudou os arquivos | Quem empresta a conta lê os arquivos em vigor, que o aviso mostra, e usa **Confirmar e retomar**. Se eles mudarem antes do clique, a tela mostra os novos e pede outra confirmação. Ou quem mudou assume com a própria conta |
| A conta de código foi removida | Escolha outra conta no mesmo formulário |
| Quem emprestava a conta saiu ou não edita mais o blueprint | Outra pessoa que edita usa **Assumir com a minha conta** |
| Três atualizações seguidas falharam | Veja a saída em **Últimas rodadas**, corrija e retome. Se outra pessoa mudou os arquivos nesse meio-tempo, o aviso passa a pedir a leitura deles |

## Quando o teste falha

Quem fez o blueprint e quem empresta a conta recebem um aviso, uma vez por rodada. Em **Ver a saída** está o fim do que os comandos escreveram.

| Mensagem | O que fazer |
|---|---|
| "`npm test` terminou com o código 1" | Leia a saída, corrija e salve outra versão. Se a falha não é da versão, use **Testar de novo** |
| "a preparação da sandbox não terminou" | O `postStartCommand` ou o clone falhou. Costuma ser um domínio que a [lista de saída](../architecture/04-seguranca.md) não libera |
| "passou do prazo dos comandos" | Deixe em `checks` só o que prova que o ambiente funciona, e não a suíte inteira |
| "a conta ou as regras não deixaram abrir a sandbox de teste" | O motivo está em **Ver a saída**, para quem edita. Costuma ser uma conta que não alcança o repositório |
| "a sandbox de teste caiu antes de responder" | Foi tentado duas vezes. Costuma ser falta de memória: veja `hostRequirements` |
| "a imagem da sandbox desta instalação é anterior a este recurso" | Num blueprint com Dockerfile, use **Construir de novo**. Nos outros, atualize a imagem da plataforma |

**Testar agora** confere a versão em vigor, sem mudar nada. Serve para saber se ela ainda funciona com o repositório de hoje.

## Para quem administra

- As sandboxes de teste aparecem no uso como reservas, e na auditoria como `sandbox.create`, com o blueprint e a pessoa.
- Ligar, desligar e trocar a conta ficam em `blueprint.upkeep`; o teste pedido, em `blueprint.test`; o cancelado, em `blueprint.run_cancel`; o que falhou, em `blueprint.test_failed`; a imagem refeita, em `blueprint.refresh`; e a atualização que parou, em `blueprint.upkeep_paused`.
- Blueprints parados há mais de 7 dias disparam o alerta `RemoteAgentsManutencaoParada`.
- As métricas e a rotina `blueprint_upkeep` estão em [observabilidade](observabilidade.md), e os eventos `blueprint.updated` e `blueprint.update_failed`, em [webhooks](../development/webhooks.md).
- Depois de [restaurar um backup](backup.md), as versões que estavam em teste ficam como "não passou no teste": salve-as de novo.
