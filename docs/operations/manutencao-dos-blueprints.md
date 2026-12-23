# Manutenção dos blueprints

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

- **Quem salva empresta uma vaga** entre as próprias sandboxes. O teste só roda se sobrar uma, e sai se a pessoa precisar dela. Depois de 24 horas de espera, ele falha.
- **O repositório é lido com uma conta de código pessoal**, de quem o escolheu. A de um time não serve. Se outra pessoa salva uma versão, o teste usa a conta dela, e falha se ela não alcança o repositório.
- **Assumir com a minha conta** troca quem empresta. Quem edita o blueprint pode assumir, sempre com uma conta própria.
- O teste só lê aquele repositório: o envio é recusado.

### O que o teste não cobre

Ele não recebe as variáveis de ambiente, o login dos agentes nem os perfis de ninguém. Um pacote privado que dependa de uma variável não será instalado, e o teste falha. Uma sandbox num tamanho menor que o do blueprint também pode falhar onde o teste passou.

### Quem vê o quê

| | Quem usa o blueprint | Quem o edita |
|---|---|---|
| Se é testado, os comandos e o resultado de cada rodada | Sim | Sim |
| O repositório do teste e a saída dos comandos | Não | Sim |
| Ligar, testar agora, cancelar e assumir | Não | Sim, só pelo navegador |

A saída passa por um filtro de formatos conhecidos de segredo, mas não escreva um comando que mostre um.

## Quando o teste falha

Quem fez o blueprint e quem empresta a conta recebem um aviso, uma vez por rodada. Em **Ver a saída** está o fim do que os comandos escreveram.

| Mensagem | O que fazer |
|---|---|
| "`npm test` terminou com o código 1" | Leia a saída, corrija e salve outra versão. Se a falha não é da versão, use **Testar de novo** |
| "a preparação da sandbox não terminou" | O `postStartCommand` ou o clone falhou. Costuma ser um domínio que a [lista de saída](../architecture/04-seguranca.md) não libera |
| "passou do prazo dos comandos" | Deixe em `checks` só o que prova que o ambiente funciona, e não a suíte inteira |
| "não sobrou uma vaga entre as sandboxes em 24 horas" | Desligue uma sandbox e teste de novo |
| "a sandbox de teste caiu antes de responder" | Foi tentado duas vezes. Costuma ser falta de memória: veja `hostRequirements` |
| "a imagem da sandbox desta instalação é anterior a este recurso" | Num blueprint com Dockerfile, use **Construir de novo**. Nos outros, atualize a imagem da plataforma |

**Testar agora** confere a versão em vigor, sem mudar nada. Serve para saber se ela ainda funciona com o repositório de hoje.

## Para quem administra

- As sandboxes de teste aparecem no uso como reservas, e na auditoria como `sandbox.create`, com o blueprint e a pessoa.
- Ligar, desligar e trocar a conta ficam em `blueprint.upkeep`; o teste pedido, em `blueprint.test`; o cancelado, em `blueprint.run_cancel`; o que falhou, em `blueprint.test_failed`.
- As métricas e a rotina `blueprint_upkeep` estão em [observabilidade](observabilidade.md), e os eventos `blueprint.updated` e `blueprint.update_failed`, em [webhooks](../development/webhooks.md).
- Depois de [restaurar um backup](backup.md), as versões que estavam em teste ficam como "não passou no teste": salve-as de novo.
