# Conferir a assinatura no cluster

Com `imageSignatures` ligado, o cluster só cria um pod da plataforma ou de uma sandbox se a imagem for conhecida e, sendo da plataforma, se tiver a assinatura de quem a publicou. Vale também para quem criar um pod sem passar pelo control plane. Vem desligado. Foi provado com as imagens publicadas da 0.6.0 e o Kyverno 1.20.0. O porquê do desenho está no [ADR 0054](../adr/0054-assinatura-conferida-no-cluster.md).

| Imagens | O que o cluster exige |
|---|---|
| Da plataforma: `controlplane`, `relay`, `egress`, `web`, `sandbox`, `dockerd` e `web-editor` | Digest e assinatura |
| Construídas na instalação: blueprints com Dockerfile e agentes | Digest e o endereço do registry do cluster |
| Dos agentes, do navegador, do verificador e do registry (`images.agents`, `images.browser`, `images.scanner` e `registry.image`), e as que você declarar | Digest e o repositório |
| Qualquer outra | Recusada |

**O digest prova que o conteúdo é o que foi escolhido, e não quem o construiu.** Para o que a instalação constrói, quem confere a origem é o control plane, com a [assinatura dele](seguranca-blueprints.md), que o Kyverno não sabe ler.

## Ligar

1. **Instale o [Kyverno](https://kyverno.io/docs/installation/) 1.20 ou mais novo**, se o cluster ainda não o tem. O chart não o instala. Use três réplicas: sem ele, nenhuma sandbox é criada nem retomada.

   ```bash
   helm upgrade --install kyverno kyverno --repo https://kyverno.github.io/kyverno/ \
     --version 3.10.0 -n kyverno --create-namespace --set admissionController.replicas=3
   ```

2. **Aponte todas as imagens por digest.** As da plataforma já vêm assim no chart publicado. As outras são suas, e o chart diz qual falta:

   ```yaml
   images:
     agents:
       claude: registry.example.com/remote-agents/agent-claude:0.12.0@sha256:…
   registry:
     image: registry:2.8.3@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373
   ```

   `docker buildx imagetools inspect <imagem>` mostra o digest.
3. **Declare o que mais roda nos dois namespaces**, sem etiqueta nem digest. Os pods é que precisam usar o digest. Sem isto, eles são recusados:

   ```yaml
   imageSignatures:
     trusted:
       - registry.example.com/remote-agents/backup # o CronJob do backup
       - registry.example.com/acme/node            # um blueprint com imagem pronta, sem Dockerfile
   ```

4. **Ligue primeiro só para relatar**, se a instalação já tem sandboxes:

   ```yaml
   imageSignatures:
     enabled: true
     auditOnly: true
   ```

   Crie e retome sandboxes, e veja o que seria recusado:

   ```bash
   kubectl get events -A --field-selector reason=PolicyViolation
   ```

   O cluster guarda os eventos por cerca de uma hora. Com o controlador de relatórios do Kyverno, que vem na instalação padrão dele, veja também `kubectl get policyreports -A`. Sem nada a recusar, tire `auditOnly`.
5. **Confira que está valendo.** Uma imagem qualquer precisa ser recusada:

   ```bash
   kubectl -n ra-control run prova --image busybox --dry-run=server
   ```

   A resposta traz `imagens sem digest`. Se ela disser `created`, a política não está em vigor: veja se o Kyverno está no ar.

Se o registry pede senha, crie o Secret dele também **no namespace do Kyverno** e ponha o nome em `imageSignatures.pullSecrets`. Se o Kyverno não está no namespace `kyverno`, ajuste `controllerNamespace`.

### O que muda numa instalação que já existe

- **Nada que está no ar cai.** A conferência é na criação e na retomada.
- **Uma sandbox criada por etiqueta não retoma mais.** São as de antes da [verificação das imagens](versoes.md#segurança-das-imagens) e as que usam um agente apontado por etiqueta. Recrie-as antes de ligar.
- **As sandboxes da 0.1.0 também não**: ela foi assinada com o nome antigo do repositório.

### Mudar de registry

Durante a atualização, quem confere é a política que já está no cluster, e ela não conhece o endereço novo. Faça em dois passos:

1. Atualize só com os endereços novos em `repositories`, um por imagem, sem mexer em `images`:

   ```yaml
   imageSignatures:
     repositories:
       - registry.example.com/remote-agents/controlplane
       - registry.example.com/remote-agents/relay # e os das outras quatro
   ```

2. Atualize de novo com `images` no endereço novo. Em `repositories`, deixe agora os **antigos** de `sandbox` e `dockerd`, até nenhuma sandbox usá-los mais: sem isso, elas não retomam.

Trocar `identity` por `publicKey` segue a mesma ideia: ligue a chave antes, com as imagens que já estão no ar assinadas por ela, e só depois mude de versão.

## Quando algo para de responder

| Situação | Sandbox ligada | Criar ou retomar | Suspender e apagar | Atualizar a plataforma |
|---|---|---|---|---|
| Kyverno fora do ar | Continua | Recusado na hora | Funciona | O Helm recusa, e o que está no ar continua |
| Chaves do Sigstore fora do ar | Continua | Funciona com a imagem conferida na última hora; as outras são recusadas | Funciona | O Helm recusa as imagens novas |
| Registry fora do ar | Continua | O mesmo, e o nó precisa já ter a imagem | Funciona | O Helm recusa as imagens novas |

O registro de transparência (Rekor) não é consultado: a prova dele acompanha a assinatura.

**Um pod que o próprio cluster precise recriar também espera.** Se o nó do control plane cair com o Kyverno fora, a plataforma só volta depois dele. Volte o Kyverno primeiro. Se não der, desligue a conferência, sabendo que qualquer imagem volta a ser aceita:

```bash
kubectl delete imagevalidatingpolicy ra-exec-signatures
```

O próximo `helm upgrade` a recria. Os outros namespaces do cluster não são afetados por esta política.

O motivo de uma recusa aparece no erro da sandbox, no do Helm e, para um pod, nos eventos do namespace:

| O erro diz | O que fazer |
|---|---|
| `imagens sem digest` | Aponte a imagem por digest |
| `imagens de fora da plataforma` | Se ela é sua, inclua o repositório em `trusted` |
| `sem a assinatura esperada, ou sem como conferi-la agora` | [Confira à mão](versoes.md#conferir-a-assinatura). Se a assinatura está certa, o registro do Kyverno diz o que ele não alcançou. Se não está, **não use a imagem** |
| `failed calling webhook` | O Kyverno não respondeu |

## Espelho interno

Copie com o [oras](https://oras.land/docs/installation) e **`-r`**, que leva junto a assinatura, o SBOM e a proveniência. O digest não muda:

```bash
VERSION=0.12.0
for image in controlplane relay egress web sandbox dockerd web-editor; do
  oras cp -r ghcr.io/tarcisiojr/remote-agents/$image:$VERSION registry.example.com/remote-agents/$image:$VERSION
done
```

**Não use o `cosign copy`:** a versão 3.1 não leva as assinaturas neste formato, e a cópia fica sem nenhuma. Confira a cópia com o `cosign verify` do [guia de versões](versoes.md#conferir-a-assinatura), trocando o endereço: a identidade continua a mesma.

Depois, aponte `images.*` para o espelho, com o digest. O endereço exigido acompanha esses valores; numa instalação que já confere, [mude em dois passos](#mudar-de-registry). O mesmo vale para as imagens copiadas para o [registry do cluster](versoes.md#com-o-registry-do-cluster): use `-r` lá também.

### Outra identidade

Se você publica de um fork, o chart que ele publica já exige a identidade dele. Para outro workflow, mude `identity`, uma expressão regular comparada com o texto inteiro, e `issuer`:

```yaml
imageSignatures:
  identity: https://git\.example\.com/acme/remote-agents//\.gitlab-ci\.yml@refs/tags/v.*
  issuer: https://git.example.com
```

Não aceite qualquer branch: quem escreve num deles passaria a assinar.

### Assinar de novo, com a sua chave

Serve para quem aprova cada versão antes de usá-la, e dispensa o Sigstore. Assine **pelo digest**, depois de conferir a assinatura original:

```bash
cosign generate-key-pair # guarde a cosign.key fora do cluster
cosign sign --key cosign.key --use-signing-config=false --tlog-upload=false \
  registry.example.com/remote-agents/controlplane@sha256:…
```

```yaml
imageSignatures:
  publicKey: |
    -----BEGIN PUBLIC KEY-----
    …
    -----END PUBLIC KEY-----
```

Com `publicKey`, só ela vale: `identity` e `issuer` são ignorados. Assine as seis imagens, e as versões que as sandboxes existentes ainda usam, antes de ligar.

## Sem saída para a internet

| Como | Funciona? |
|---|---|
| **`publicKey`**, com o espelho interno | Sim. É o recomendado: o Kyverno só fala com o seu registry |
| `identity`, com `tuf.mirror` e `tuf.root` | Sim, se você mantém um espelho do [repositório TUF do Sigstore](https://github.com/sigstore/root-signing) atualizado: os arquivos vencem em dias |
| `identity`, com `trustedRoot` | Só a partir do Kyverno 1.20.1. O 1.20.0 tenta a internet mesmo assim e recusa tudo. Gere o arquivo de novo quando o Sigstore trocar as chaves |
| `identity`, sem mais nada | Não. O Kyverno busca as chaves em `tuf-repo-cdn.sigstore.dev`, e tudo é recusado |

Se a saída passa por um proxy, configure-o no Kyverno. Se o proxy inspeciona o TLS, entregue também a CA dele, em `admissionController.caCertificates`: sem ela, tudo é recusado com `certificate signed by unknown authority`.

## O que isto não faz

- **Não protege de quem administra o cluster.** Quem pode criar uma `PolicyException`, mudar a política ou remover o Kyverno passa por cima dela. Dê essas permissões a poucos.
- **Não confere o SBOM, a proveniência nem as falhas** das imagens.
- **Não impede uma versão antiga**: ela também foi assinada.
- **Não olha os outros namespaces** do cluster, nem os recursos sem pod próprio: um Job recusado aparece nos eventos dele, e não no comando que o criou.
