# 0009 — Registry do cluster para as imagens dos blueprints

- **Status:** Aceito
- **Data:** 2026-12-20

## Contexto

Um blueprint com Dockerfile precisa virar imagem. No Docker local, o próprio Docker constrói e guarda a imagem. No Kubernetes não há onde construir nem de onde os nós baixem: a imagem precisa ser construída em algum lugar isolado e servida aos nós.

## Decisão

- **Build num pod descartável, na microVM**, com o mesmo `dockerd` das sandboxes (ADR 0008). O contêiner que roda `docker build` não tem privilégio. O pod só alcança o proxy de saída e o registry, sem DNS e com os nomes gravados no `/etc/hosts`. O construtor clássico é o único que aceita `--add-host` nos passos `RUN`.
- **Registry do cluster** (`registry:2`, opcional no chart, `registry.enabled`), sem TLS e sem senha, num Service com **ClusterIP fixo**. Os nós baixam dele pelo IP, com um espelho HTTP no containerd (`/etc/rancher/k3s/registries.yaml` no k3s).
- A rede é a trava: só os pods de build, o control plane (que apaga imagens sem uso) e os nós chegam ao registry. As sandboxes não chegam: a saída delas só vai ao Relay e ao proxy.
- **A imagem base vai ao registry na instalação** e o `dockerd` de build usa o registry como espelho do Docker Hub. Assim o `FROM` dos blueprints continua com o nome da imagem base, sem mudar os blueprints salvos.

## Alternativas consideradas

- **Importar no containerd do nó** (como faz o `install.sh` com as imagens da plataforma): exige acesso ao host e só serve com um nó.
- **Kaniko ou BuildKit sem root**: dispensam o privilégio, mas não usam a rede das sandboxes nem aceitam nomes gravados sem DNS. O `dockerd` já está isolado na microVM.
- **Registry externo (Harbor, ECR)**: é o caminho em produção com vários clusters, e basta apontar `CP_KUBE_REGISTRY` para ele. Para a instalação mínima, seria mais um serviço e mais uma credencial.

## Consequências

- O espaço não volta sozinho: apagar uma imagem só remove a referência. A coleta de lixo do registry (`registry garbage-collect`) precisa do registry parado ou somente leitura. A plataforma a faz com `registry.compact.enabled` ([ADR 0031](0031-limpeza-das-imagens.md)).
- Cada nó precisa do espelho no containerd; nós além daquele em que o registry roda entram em `registry.nodeCIDRs`.
- Uma imagem construída sobrevive ao nó: se o kubelet a apagar por falta de disco, o nó a baixa de novo.
- Sem TLS, quem estiver na rede do cluster e passar pelas políticas lê as imagens. Elas não podem guardar segredos; a checagem de segredos do "Salvar como blueprint" não cobre o Dockerfile.
