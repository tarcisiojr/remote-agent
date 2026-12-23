# Segurança dos blueprints

A imagem de cada blueprint com Dockerfile e de cada agente cadastrado é usada pelo conteúdo exato, assinada pela instalação e verificada contra falhas conhecidas. O porquê está no [ADR 0026](../adr/0026-verificacao-e-assinatura-das-imagens.md). A que destinos da internet as sandboxes de um blueprint chegam é outro assunto: [rede](rede.md).

## O que cada pessoa vê

Em **Configurações → Blueprints**, cada versão mostra o que a verificação achou e a data dela. **Ver falhas** separa:

| Grupo | O que é | Impede? |
|---|---|---|
| Desta versão | O que o Dockerfile acrescentou | Conforme a regra |
| Com exceção | O que um administrador aceitou, por um prazo | Não |
| Da imagem base | O que já vem na imagem da plataforma | Não: atualizar a plataforma é o que corrige |

Se uma versão nova é impedida, a anterior continua valendo. Para resolver, atualize o pacote e salve outra versão. Se o pacote já se atualiza sozinho no build, **Construir de novo** basta: com os mesmos arquivos, ou quando a versão anterior tem falha com correção, todos os passos rodam outra vez, sem o cache.

"Não verificada" quer dizer que não se sabe, e a tela diz por quê. Uma imagem sem nenhum pacote que o verificador reconheça, como a de um agente que é um executável só, também fica assim: não há o que procurar na base de falhas. **Verificar de novo** pede outra verificação, no máximo a cada 10 minutos.

As regras sobre falhas valem para as sandboxes novas. As abertas e as suspensas continuam, mesmo que o ambiente delas precise ser refeito. Nesse caso, só a assinatura é conferida: se ela não conferir, a sandbox continua suspensa, com o motivo e com o que está no volume, e dá para tentar de novo depois de resolver.

## As regras

Em **Configurações → Segurança → Imagens dos blueprints** ([como as regras funcionam](politicas-de-seguranca.md)):

| Regra | Padrão numa instalação nova | Quem já usava |
|---|---|---|
| Impedir versões com falhas | Críticas | Só avisar |
| Contar falhas sem correção | Não contam | Não contam |
| Imagens não verificadas | Só avisar | Só avisar |

Uma falha que só se conhece depois que a imagem entrou em uso avisa na hora quem cuida do blueprint, ou quem administra, se for de um agente. Ela só impede 7 dias depois. Isso vale também para a imagem que entrou em uso sem ser verificada.

Antes de escolher **Impedir** para as não verificadas, confira em **Verificação e assinatura**, na mesma tela, se a base de falhas está em dia. Sem ela, nenhuma versão nova passaria a valer.

## Exceções

O administrador aceita uma falha em **Ver falhas → Aceitar**, com o motivo e um prazo de 1 a 90 dias, só naquele blueprint ou em todas as imagens. A exceção vale para aquela falha naquele pacote, e não para outras.

- As em vigor aparecem em **Configurações → Segurança**, onde podem ser encerradas antes.
- O autor é avisado uma semana antes de ela vencer; se o prazo for de menos de duas semanas, na metade dele.
- **Agente cadastrado impedido:** ele fica fora das sandboxes novas, e os outros agentes continuam. **Agentes homologados** e a escolha de agente dizem o motivo. Só é recusada a sandbox que nasceria para ele, como a de um gatilho que o usa. Numa instalação nova dele, a instalação falha, e a anterior continua valendo. A saída dela diz a falha e o pacote. Instalar de novo costuma trazer a correção. Para aceitar a falha, copie os dois em **Configurações → Segurança → Exceções das imagens → Aceitar para um agente**, e instale o agente de novo.
- Registrar, encerrar e vencer ficam na auditoria: `image_exception.create`, `image_exception.revoke` e `image_exception.expire`.

## A base de falhas

A plataforma baixa a base do Trivy uma vez por dia, de `ghcr.io`, por uma porta do proxy de saída que as sandboxes não alcançam. Nada sobre as suas imagens é enviado.

**Espaço:** a base ocupa uns 3,3 GB, e o dobro durante a troca. Deixe 8 GB livres. Durante o download, as verificações continuam com a antiga; sem nenhuma, a imagem consta como não verificada e é verificada quando a base chega. Sem espaço, a antiga continua em uso, com aviso. Com mais de 7 dias, ela não vale, e as imagens passam a constar como não verificadas.

| | Compose (`deploy/compose/.env`) | Chart |
|---|---|---|
| Verificador, sempre por digest; vazio desliga | `CP_SCAN_IMAGE` | `images.scanner` |
| De onde vem a base; `off` não baixa | `CP_SCAN_DB_REPOSITORY` | `scan.dbRepository` |
| Base dos pacotes Java | `CP_SCAN_JAVA_DB_REPOSITORY` | `scan.javaDBRepository` |
| Domínios da porta própria do proxy | — | `scan.allow` |
| Volume | `ra-vulndb` | `scan.size`, `scan.storageClass`, `scan.accessMode` |

No Kubernetes, o verificador precisa do registry do cluster (`registry.enabled`): é de lá que ele lê a imagem. Com mais de um nó, o volume precisa ser `ReadWriteMany`.

### Rede que inspeciona o TLS

No Compose, a CA que já está em [`deploy/certs`](../../deploy/certs/README.md) vale também aqui. No chart, crie um ConfigMap com as CAs em chaves terminadas em `.crt` e aponte `scan.caConfigMap` para ele:

```bash
kubectl -n ra-control create configmap scan-ca --from-file=empresa.crt
```

### Sem internet

Copie a base para um registry que a instalação alcance e aponte `scan.dbRepository` e `scan.javaDBRepository` para ele. Com o registry do cluster, por um encaminhamento de porta, com o [oras](https://oras.land/docs/installation):

```bash
kubectl -n ra-control port-forward svc/registry 5000:5000 &
oras cp --to-plain-http ghcr.io/aquasecurity/trivy-db:2 localhost:5000/trivy-db:2
oras cp --to-plain-http ghcr.io/aquasecurity/trivy-java-db:1 localhost:5000/trivy-java-db:1
```

```yaml
scan:
  dbRepository: 10.43.250.250:5000/trivy-db:2
  javaDBRepository: 10.43.250.250:5000/trivy-java-db:1
```

Repita a cópia todo dia, ou ao menos a cada semana. Num registry seu, fora do cluster, inclua o domínio em `scan.allow`.

Com `off`, a plataforma não baixa nada e usa a base que você puser no volume, em `current/db` e `current/java-db`, com o `metadata.json` de cada uma.

## A assinatura

Cada imagem é assinada quando fica pronta, com uma chave que nasce no cofre e não sai dele a não ser para a memória do control plane. A sandbox nova é recusada se a assinatura não for desta instalação ou for de outra imagem ou versão. A recusa vai para a auditoria (`image.signature_failed`) uma vez por mudança, e dispara o alerta `RemoteAgentsAssinaturaRecusada`. Um agente homologado com a assinatura errada recusa todas as sandboxes novas.

Se isso acontecer sem que alguém tenha mexido no banco ou restaurado só parte de um backup, investigue antes de construir de novo.

**Trocar a chave**, em **Configurações → Segurança → Verificação e assinatura**:

- **Troca de rotina:** as imagens são assinadas de novo, e nada para. A chave anterior ainda confere por 24 horas.
- **A chave pode ter vazado:** ela deixa de valer na hora. Todo blueprint com Dockerfile e todo agente cadastrado precisa ser construído de novo antes de abrir sandboxes. As que já existem continuam.

O backup leva a chave junto com os outros segredos do cofre. Restaurar o banco sem o cofre faz todas as imagens serem recusadas.

## Exigir o digest no cluster

`sandboxes.requireDigest: true` faz o cluster recusar, no namespace das sandboxes, a imagem de blueprint ou de agente que venha do registry do cluster por etiqueta. É uma segunda barreira: vale mesmo para quem criar um pod sem passar pela plataforma.

- **Instalação nova:** ligue. Com o registry do cluster, aponte os agentes por digest:

  ```yaml
  sandboxes:
    requireDigest: true
  images:
    agents:
      claude: 10.43.250.250:5000/remote-agents/agent-claude@sha256:…
  ```

  `oras resolve --plain-http localhost:5000/remote-agents/agent-claude:$VERSION` mostra o digest.
- **Instalação que já existia:** as sandboxes criadas antes usam a etiqueta e **deixariam de retomar**. Ligue só depois de recriá-las.

Para o cluster recusar também as imagens de fora e conferir a assinatura das da plataforma, veja [Conferir a assinatura no cluster](assinatura-no-cluster.md).

## O que isto não faz

- **Não detecta um Dockerfile mal-intencionado.** O verificador lê o que a imagem declara ter; quem quiser esconder um pacote consegue.
- **Não verifica o que é instalado depois**, na sandbox aberta ou no `postStartCommand`, nem as dependências do repositório.
- **Não verifica as imagens de fora** que um administrador escolher em `image`, sem Dockerfile: elas constam como não verificadas.
- **Não corrige sozinha.** Uma imagem antiga continua antiga até alguém salvar uma versão nova ou ligar a [atualização automática](manutencao-dos-blueprints.md#atualizar-automaticamente).
