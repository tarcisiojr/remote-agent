# 08 — Implantação

## Topologia

```mermaid
flowchart TB
    subgraph DC[Datacenter / nuvem privada da empresa]
        subgraph C1[Cluster control]
            cp[Control plane<br/>serviços Go + Web UI]
            pg[(CloudNativePG)]
            nats[(NATS JetStream)]
            bao[(OpenBao)]
            harbor[(Harbor)]
            minio[(MinIO)]
            kc[Keycloak<br/>ou SSO existente]
        end
        subgraph C2[Cluster exec — VLAN isolada]
            kata[Nós Linux<br/>RuntimeClass Kata]
            kv[Nós KubeVirt<br/>Windows]
            as[agent-sandbox controller]
        end
        subgraph MAC[Hosts Apple Silicon]
            orch[Orchard workers]
        end
        egress[Egress Proxy<br/>Envoy ou Squid]
    end
    C2 --> egress
    MAC --> egress
    C2 -->|TLS + token por sandbox| cp
    MAC -->|TLS + token por sandbox| cp
```

## Componentes de infraestrutura

| Função | Escolha |
|---|---|
| Orquestração | Kubernetes (dois clusters: `control` e `exec`) |
| Sandboxes Linux | `kubernetes-sigs/agent-sandbox` + Kata Containers |
| VMs Windows | KubeVirt |
| VMs macOS | Tart + Orchard 🔬 (licença Fair Source; EULA da Apple exige hardware Apple) |
| Rede | Cilium (NetworkPolicy default-deny, observabilidade de fluxos) |
| Egress | Envoy ou Squid com allowlist e Credential Injector 🔬 |
| Banco | Postgres via CloudNativePG |
| Mensageria | NATS JetStream |
| Secrets | OpenBao (fork aberto do Vault) |
| Registry | O do cluster, para o que a plataforma constrói; as imagens dela vêm do registry em que foram publicadas |
| Objetos | MinIO |
| Identidade | Keycloak ou o IdP corporativo existente (OIDC), ou só contas da plataforma (`auth.mode=local`, com `auth.adminEmail` e `ADMIN_PASSWORD` no Secret, de 12 caracteres ou mais). O administrador soma outros provedores pela interface |
| Entrega | GitOps com Argo CD + Helm charts |
| Observabilidade | Prometheus e Grafana ([implementado](../operations/observabilidade.md)); registros em JSON para o coletor que houver (Loki ou outro); exportação de auditoria para o SIEM |
| Admissão | `sandboxes.requireDigest`: só aceita por digest as imagens construídas na instalação. `imageSignatures`: com o Kyverno, só aceita as imagens da plataforma com a assinatura esperada, e as outras conhecidas, por digest ([guia](../operations/assinatura-no-cluster.md)). As duas vêm desligadas |

### Rastreamento sem OpenTelemetry

Por ora, o que liga um pedido ao que ele causou é o `X-Request-Id`, presente nos registros do control plane e do Relay. O OpenTelemetry ficou de fora: são três processos nossos, com poucos saltos, e o SDK com o exportador somaria mais dependências que tudo o que as métricas pediram, e ainda um coletor para operar. Vale rever se surgirem mais serviços entre o pedido e a sandbox, ou quando for preciso medir onde o tempo se perde dentro de um pedido. O número já é propagado entre os serviços, no mesmo caminho que o contexto de um rastreamento usaria.

## Provider Kubernetes (implementado)

`CP_PROVIDER=kubernetes` faz o control plane criar as sandboxes pela API do cluster, com a service account do próprio pod. O chart `deploy/helm/remote-agents` instala a plataforma e cria o namespace de execução, as políticas de rede e o RBAC.

| Conceito | No cluster |
|---|---|
| Sandbox | StatefulSet de uma réplica; suspender leva a zero |
| Workspace, home e blueprint salvo | PVCs independentes do StatefulSet |
| Variáveis e tokens | Secret por sandbox, que o control plane cria mas não consegue ler |
| Endurecimento | Perfil `restricted` imposto pelo namespace, sem token de service account |
| Rede | Tudo negado, menos Relay e proxy de saída. Sem DNS |

Configuração: `CP_KUBE_NAMESPACE` (`ra-exec`), `CP_KUBE_RUNTIME_CLASS` (ex.: `kata`), `CP_KUBE_STORAGE_CLASS`, `CP_KUBE_WORKSPACE_SIZE` (20Gi), `CP_KUBE_HOME_SIZE` (5Gi) e `CP_KUBE_LOGIN_ACCESS_MODE`.

Conexão com o Relay:

- **Relay:** `RELAY_TLS_CERT_FILE` e `RELAY_TLS_KEY_FILE`. O certificado renovado (ex.: pelo cert-manager) vale sem reiniciar.
- **Control plane:** `CP_RELAY_URL` com `https://`, `CP_AGENT_RELAY_URL` com `wss://` e `CP_RELAY_CA_FILE` com a CA. Sem TLS, ele não inicia neste modo.
- A CA é gravada na sandbox quando ela é criada. Se a CA mudar, as sandboxes existentes precisam ser recriadas; mantenha a CA estável e renove só o certificado.

Pontos de atenção:

- **Sem `CP_KUBE_RUNTIME_CLASS`, o isolamento é o de container comum**, que divide o kernel com o nó. Não use assim em produção.
- **O proxy precisa ver o IP do pod**, sem NAT no caminho: é assim que ele aplica a [rede de cada blueprint](../operations/rede.md#o-que-a-rede-precisa-garantir). Com NAT, as listas ficam indisponíveis, e a tela avisa.
- **O CNI precisa descartar origem forjada.** Sem isso, uma sandbox com root usaria também os destinos de outra. A rede padrão do k3s (flannel) aplica NetworkPolicy, mas deixou root numa sandbox se passar pelo proxy. Testado com Calico. Se o cluster for só IPv4, bloqueie o IPv6 dos pods: toda interface tem um endereço IPv6 local que alcança o nó (ver `deploy/vm/setup.sh`).
- **O CNI precisa bloquear até a política valer.** No kindnet, do kind, um pod novo sai livremente nos primeiros instantes; como a preparação do blueprint roda nessa hora, isso bastaria para vazar dados. `deploy/vm/test-isolation.py` testa esse intervalo com Calico.
- **A StorageClass precisa limitar o volume.** A `local-path`, do k3s, ignora o tamanho pedido, e uma sandbox encheria o disco de todas. Testado com o OpenEBS LVM LocalPV, que cria um volume lógico por PVC (ver `deploy/vm/setup.sh`). Com `ReadWriteOnce`, ela também precisa deixar vários pods do mesmo nó usarem o volume do login (`shared: "yes"` no OpenEBS).
- **A memória das microVMs precisa caber em `/dev/shm`.** O Kata guarda ali a memória de todas, e o padrão do Linux é metade da RAM. Cheio, ele trava todas as microVMs do nó, mesmo com RAM livre. Monte `/dev/shm` com o tamanho da RAM e reserve memória para o sistema no kubelet (`system-reserved`), como faz o `deploy/vm/setup.sh`. Com microVM, a sandbox reserva no cluster toda a memória do seu limite; sem espaço, ela não inicia e o erro diz por quê.
- **Inclua em `egress.blockedCIDRs` todas as redes internas**, mesmo as de faixa pública ou incomum. Há provedores de nuvem cuja rede privada fica fora das faixas usuais (RFC 1918): sem declará-la, uma sandbox alcançaria, pelo proxy, outras máquinas da conta. Definir a lista substitui a padrão do chart, então repita as faixas dela.
- O volume do login é o mesmo em todas as sandboxes do usuário. Com mais de um nó, ele precisa de armazenamento `ReadWriteMany`; com `ReadWriteOnce`, sandboxes do mesmo usuário ficam presas ao mesmo nó.
- **A sandbox não tem DNS**, porque consultas a nomes externos serviriam para vazar dados. O control plane resolve os nomes do Relay e do proxy a cada início e os grava no pod. Quem resolve os domínios liberados é o proxy; programas que ignoram `HTTPS_PROXY` não saem. Se esses dois Services forem recriados com outro IP, suspenda e retome as sandboxes.
- Usamos StatefulSet em vez do `agent-sandbox` para não depender de um controlador extra; a interface `Provider` permite trocar depois.

`make kube-check` instala o chart num cluster kind descartável. Ele entra pela interface, cria, suspende, retoma e apaga uma sandbox, e testa o RBAC, as políticas de rede e os snapshots.

`make kube-upgrade-check` ensaia, em outro cluster, a [atualização](../operations/versoes.md#atualizar) da última versão publicada para o código atual: a sandbox ligada continua com a sessão, a suspensa volta com o arquivo e uma nova abre. No mesmo cluster, prova a rede por blueprint, o teste de uma versão antes de ela valer e a [recuperação do disco do registry](../operations/limpeza-de-imagens.md#o-disco-do-registry-do-cluster). O kind não tem microVM, e o ensaio usa o runc no lugar dela: o isolamento é provado só na [VM de teste](../../deploy/vm/README.md).

`make kube-standby-check` liga a [reserva](../operations/alta-disponibilidade.md) num cluster de dois nós, duas vezes: com `PART=controlplane`, vindo da 0.7.0, e com `PART=relay`, da 0.9.0, em que só o control plane tinha reserva. Ele congela, mata, isola e atualiza a réplica ativa, mede a parada de cada caso e desliga a opção no fim. A parte do Relay também tira do ar, de uma vez, o nó com as duas ativas.

### Docker nas sandboxes

`sandboxes.docker.enabled=true` liga o recurso e exige `sandboxes.runtimeClass` de microVM. O chart cria a `ValidatingAdmissionPolicy` que só aceita o `dockerd` da plataforma como contêiner privilegiado. A imagem dele é a `images.dockerd`; ao atualizar, as sandboxes que já existem precisam da anterior em `images.previousDockerd` ([versões](../operations/versoes.md#atualizar)). `sandboxes.docker.allow` libera o Docker Hub no proxy; ele aceita envio de imagens, então prefira um espelho interno.

O teste completo, com microVM e tentativas de fuga, roda numa VM Linux com virtualização aninhada: [`deploy/vm`](../../deploy/vm/README.md).

### Build de blueprints

Com `registry.enabled=true` (exige o Docker nas sandboxes), a plataforma constrói os blueprints com Dockerfile num pod descartável na microVM e guarda as imagens num registry do cluster ([ADR 0009](../adr/0009-registry-do-cluster-para-blueprints.md)). Antes de ligar:

1. Escolha um IP livre da faixa de Services para `registry.clusterIP` (no k3s, `10.43.0.0/16`).
2. Configure em cada nó um espelho HTTP para `<clusterIP>:<porta>` (no k3s, `/etc/rancher/k3s/registries.yaml`) e ponha em `registry.nodeCIDRs` os nós além daquele em que o registry roda.
3. Copie a imagem base para o registry e aponte `images.sandbox` para ela ([como](../operations/versoes.md#com-o-registry-do-cluster)): é de lá que o build parte.

Com o registry, o chart liga também o verificador de imagens, que baixa uma base de falhas de uns 3,3 GB para o volume `ra-vulndb`. Numa instalação nova, ligue `sandboxes.requireDigest`. Espaço, rede sem internet e CAs próprias: [segurança dos blueprints](../operations/seguranca-blueprints.md#a-base-de-falhas).

O espaço das imagens apagadas só volta com o registry parado. Com `registry.compact.enabled`, a plataforma o para e o religa, a pedido ou numa hora do dia: [limpeza das imagens](../operations/limpeza-de-imagens.md#o-disco-do-registry-do-cluster).

### Preview das portas

Com `preview.domain`, o dono da sandbox abre no navegador as portas que o agente sobe, em `<sandbox>-<porta>.<domain>` ([ADR 0010](../adr/0010-preview-de-portas-da-sandbox.md)). O tráfego passa pelo control plane e pelo Relay: nada é publicado nos nós. Antes de ligar:

1. Use um domínio registrável diferente do da interface (ex.: `preview.empresa-dev.com` para a interface em `agents.empresa.com`).
2. Aponte o DNS coringa (`*.preview.empresa-dev.com`) para o ingress e crie o Secret do certificado coringa em `preview.tlsSecret`.
3. Se previews diferentes não devem se influenciar, use um domínio só para eles e peça a inclusão dele na [Public Suffix List](https://publicsuffix.org/). Sem isso, o script de um preview ainda grava cookies comuns que os outros recebem. A plataforma não lê nenhum deles com HTTPS ([ADR 0050](../adr/0050-preview-no-convite.md)).

O mesmo domínio atende quem recebeu o preview numa sessão compartilhada, em `<convite>-<porta>.<domain>`. Um proxy seu na frente precisa mandar o domínio inteiro à interface, e não só os endereços que começam com `sbx-`. O [editor no navegador](../operations/editor-no-navegador.md) usa o mesmo domínio, em `<editor>-<porta>.<domain>`; sem ele, não é oferecido.

No ambiente local o domínio é `preview.localhost:8090`; na VM de teste, `preview.localhost:8443`, pelo túnel.

### Instalação com Helm

Pré-requisitos no cluster:

- Um CNI que aplique NetworkPolicy (ex.: Cilium, Calico).
- PostgreSQL 15 ou mais novo, OpenBao (com o motor KV v2 em `secret/`) e um provedor OIDC. O chart não instala nenhum deles. O cliente OIDC precisa aceitar o retorno em `<publicURL>/api/auth/callback`.
- **Imagens:** as da plataforma já vêm no chart publicado, [assinadas](../operations/versoes.md#conferir-a-assinatura). As dos agentes não são publicadas: [construa-as](../operations/versoes.md#imagens-dos-agentes) e aponte `images.agents.claude` e `images.agents.opencode` (vazias, o agente precisa estar no blueprint). Os agentes são volumes de imagem (o recurso `ImageVolume` precisa estar ligado no cluster), e, com `sandboxes.docker`, as imagens deles ficam no registry do cluster, com o nome `remote-agents/agent-*`, como no `deploy/vm/install.sh`.

```bash
kubectl create namespace ra-control

# Certificado do Relay com tls.crt, tls.key e ca.crt, para relay.ra-control.svc.
# Com o cert-manager, basta um Certificate que grave no Secret relay-tls.

kubectl -n ra-control create secret generic remote-agents \
  --from-literal AGENT_KEY="$(openssl rand -hex 32)" \
  --from-literal RELAY_API_TOKEN="$(openssl rand -hex 32)" \
  --from-literal CP_DATABASE_URL='postgres://…' \
  --from-literal OIDC_CLIENT_SECRET='…' \
  --from-literal OPENBAO_TOKEN='…'

helm upgrade --install remote-agents oci://ghcr.io/tarcisiojr/charts/remote-agents --version 0.12.0 -n ra-control \
  --set publicURL=https://agents.empresa.com \
  --set existingSecret=remote-agents --set relay.tlsSecret=relay-tls \
  --set oidc.issuerURL=https://sso.empresa.com/realms/empresa \
  --set openbaoURL=https://openbao.empresa.com \
  --set sandboxes.runtimeClass=kata \
  --set ingress.enabled=true --set ingress.host=agents.empresa.com --set ingress.tlsSecret=agents-tls
```

Para instalar o que está no código, em vez de uma versão publicada, use `deploy/helm/remote-agents` no lugar do endereço e aponte em `images` as imagens que você construiu. Atualizar e voltar atrás: [versões](../operations/versoes.md). Antes de pôr em uso, prepare o [backup](../operations/backup.md).

O que saber antes de usar:

- **O token do OpenBao precisa ser renovável, com período de 72 horas ou mais:** o control plane o renova a cada 24 horas ([por quê](../operations/observabilidade.md#alertas-e-painel)).
- **Para trocar a `AGENT_KEY`, siga o [guia](../operations/chave-dos-agentes.md#trocar-a-chave)**, que mantém a anterior aceita durante a troca. Trocada de uma vez, os webhooks são recusados até cada dono copiar o segredo novo, e as sandboxes ligadas ficam sem conexão até renovarem o token.
- Control plane e Relay rodam com uma réplica. Uma atualização interrompe a interface por alguns segundos; as sessões continuam e os terminais reconectam. Cada um pode ter uma segunda, de reserva, que assume se a primeira cair: [alta disponibilidade](../operations/alta-disponibilidade.md).
- Desinstalar mantém o namespace das sandboxes, com os workspaces. Apague-o à mão se for o caso.
- O proxy de saída não alcança IPs internos. Para um GitLab ou GitHub Enterprise na rede da empresa, inclua o domínio em `egress.allow` e o IP em `egress.allowedCIDRs`, que vale para a NetworkPolicy e para o [próprio proxy](../operations/rede.md#destinos-na-rede-interna).
- O ingress precisa aceitar WebSocket de longa duração e uploads de 30 MB.

## Por que dois clusters

- O cluster `exec` roda código não confiável. Separá-lo do `control` limita o estrago de uma fuga de sandbox.
- Permite políticas de rede, nós e atualizações diferentes para cada um.
- O `control` não precisa de nós com virtualização aninhada.

Para um ambiente de desenvolvimento ou prova de conceito, um único cluster com namespaces separados é aceitável.

## Requisitos de nós

- Nós do `exec` com suporte a virtualização (bare metal ou VMs com nested virtualization) para Kata e KubeVirt.
- Armazenamento com suporte a snapshot de PVC (CSI) para suspender e retomar workspaces.

## Escala e disponibilidade

- Control plane com uma réplica ativa e outra de reserva: ✅ no chart, desligado de fábrica ([guia](../operations/alta-disponibilidade.md), [ADR 0058](../adr/0058-reserva-do-control-plane.md)). Várias atendendo juntas exigiria tirar da memória as operações em curso e os acessos abertos.
- Relay com uma réplica ativa e outra de reserva: ✅ com a mesma opção ([ADR 0062](../adr/0062-reserva-do-relay.md)). Depois, horizontal, com o roteamento sessão → instância do Relay no NATS.
- Postgres com réplica e backup contínuo (CloudNativePG).
- Capacidade do `exec` controlada por quotas por time e tamanho dos warm pools.
