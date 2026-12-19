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
    C2 -->|mTLS| cp
    MAC -->|mTLS| cp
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
| Registry | Harbor (com scan e verificação de assinatura) |
| Objetos | MinIO |
| Identidade | Keycloak ou o IdP corporativo existente (OIDC) |
| Entrega | GitOps com Argo CD + Helm charts |
| Observabilidade | OpenTelemetry, Prometheus, Loki, Grafana; exportação de auditoria para o SIEM |
| Admissão | Política que só aceita imagens assinadas (Kyverno ou similar) |

## Provider Kubernetes (implementado)

`CP_PROVIDER=kubernetes` faz o control plane criar as sandboxes pela API do cluster, com a service account do próprio pod. `deploy/k8s/sandboxes.yaml` cria o namespace de execução, as políticas de rede e o RBAC.

| Conceito | No cluster |
|---|---|
| Sandbox | StatefulSet de uma réplica; suspender leva a zero |
| Workspace, home e blueprint salvo | PVCs independentes do StatefulSet |
| Variáveis e tokens | Secret por sandbox, que o control plane cria mas não consegue ler |
| Endurecimento | Perfil `restricted` imposto pelo namespace, sem token de service account |
| Rede | Tudo negado, menos Relay, proxy de saída e DNS do cluster |

Configuração: `CP_KUBE_NAMESPACE` (`ra-exec`), `CP_KUBE_RUNTIME_CLASS` (ex.: `kata`), `CP_KUBE_STORAGE_CLASS`, `CP_KUBE_WORKSPACE_SIZE` (20Gi), `CP_KUBE_HOME_SIZE` (5Gi) e `CP_KUBE_HOME_ACCESS_MODE`.

Conexão com o Relay:

- **Relay:** `RELAY_TLS_CERT_FILE` e `RELAY_TLS_KEY_FILE`. O certificado renovado (ex.: pelo cert-manager) vale sem reiniciar.
- **Control plane:** `CP_RELAY_URL` com `https://`, `CP_AGENT_RELAY_URL` com `wss://` e `CP_RELAY_CA_FILE` com a CA. Sem TLS, ele não inicia neste modo.
- A CA é gravada na sandbox quando ela é criada. Se a CA mudar, as sandboxes existentes precisam ser recriadas; mantenha a CA estável e renove só o certificado.

Pontos de atenção:

- **Sem `CP_KUBE_RUNTIME_CLASS`, o isolamento é o de container comum**, que divide o kernel com o nó. Não use assim em produção.
- A home do usuário é a mesma em todas as sandboxes dele. Com mais de um nó, ela precisa de armazenamento `ReadWriteMany`; com `ReadWriteOnce`, sandboxes do mesmo usuário ficam presas ao mesmo nó.
- O DNS do cluster continua acessível e pode ser usado para vazar dados em consultas. Restrinja no CNI (ex.: política de DNS do Cilium) aos nomes do Relay e do proxy.
- Usamos StatefulSet em vez do `agent-sandbox` para não depender de um controlador extra; a interface `Provider` permite trocar depois.

`make kube-check` sobe um cluster kind descartável e testa o ciclo de vida, o RBAC, as políticas de rede e os snapshots.

## Por que dois clusters

- O cluster `exec` roda código não confiável. Separá-lo do `control` limita o estrago de uma fuga de sandbox.
- Permite políticas de rede, nós e atualizações diferentes para cada um.
- O `control` não precisa de nós com virtualização aninhada.

Para um ambiente de desenvolvimento ou prova de conceito, um único cluster com namespaces separados é aceitável.

## Requisitos de nós

- Nós do `exec` com suporte a virtualização (bare metal ou VMs com nested virtualization) para Kata e KubeVirt.
- Armazenamento com suporte a snapshot de PVC (CSI) para suspender e retomar workspaces.

## Escala e disponibilidade

- Serviços do control plane sem estado, com réplicas atrás do gateway.
- Relay horizontal: o roteamento sessão → instância do Relay fica no NATS.
- Postgres com réplica e backup contínuo (CloudNativePG).
- Capacidade do `exec` controlada por quotas por time e tamanho dos warm pools.
