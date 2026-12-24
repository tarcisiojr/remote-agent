# 0058 — Uma réplica ativa e uma de reserva no control plane

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O control plane roda numa réplica só. Se o nó dela cai, a plataforma fica fora até o Kubernetes desistir do nó e subir outra, o que leva mais de cinco minutos. As operações nas sandboxes, as travas da automação e os acessos abertos vivem na memória do processo: duas réplicas trabalhando juntas criariam sandboxes em dobro, entregariam webhooks fora de ordem e mostrariam uma sessão a quem já perdeu o convite.

## Decisão

**Uma trabalha, a outra espera.** Com `highAvailability.enabled` no chart, a segunda réplica sobe, confere a configuração e as dependências e não atende nem executa nada até ser a vez dela. Vem desligado.

**A vez tem prazo e fica no Postgres**, que já é obrigatório: se ele cai, a plataforma para de qualquer jeito. A ativa renova a cada 2 segundos. A reserva só assume se vir a mesma renovação parada por 15 segundos inteiros no próprio relógio; a ativa que não consegue renovar para em 10, contados desde antes de enviar a última que deu certo. Ninguém compara a hora de duas máquinas. A ativa conta pelo relógio que mais andou, porque errar para mais só entrega a vez cedo; a reserva, só pelo monotônico, porque errar para mais tomaria a vez de quem ainda trabalha.

**Quem perde a vez termina o processo.** Nada do que estava na memória vale mais, e um processo novo é mais simples de provar que uma limpeza. Ele volta como reserva.

**O que se atrasou não vale.** Um processo congelado não sabe que perdeu a vez, então o prazo sozinho não basta. Há duas barreiras:

- **No banco:** cada conexão da ativa segura uma trava com o número da vez. Quem assume muda o número, encerra as conexões que seguram os anteriores e só começa depois de o Postgres confirmar que não sobrou nenhuma. Uma gravação atrasada encontra a conexão fechada.
- **Na rede:** toda leitura e escrita da ativa, para dentro e para fora, confere o prazo antes. Um processo descongelado não manda mais nada às telas, ao cofre nem a serviços externos, com uma exceção: se ele congelou entre conferir o prazo e escrever, aquela escrita sai. É um trecho só, como um pedido que já tinha saído antes de uma queda, e no banco ela não vale.

**O tráfego segue um rótulo no pod**, que a ativa põe em si e tira das outras. O control plane ganha `list` e `patch` nos pods do namespace da plataforma, e uma `ValidatingAdmissionPolicy` reduz isso a esse rótulo, só nas réplicas dele.

**As tabelas da vez ficam fora das migrações** e só nascem com a opção ligada. Quem não a usa não muda, e dá para voltar à versão anterior.

## Alternativas consideradas

- **Várias réplicas atendendo juntas:** exige tirar da memória as travas, as filas e os acessos abertos. É outro projeto, e não é preciso para sobreviver à queda de um nó.
- **`Lease` do Kubernetes:** mais uma dependência para a vez, sem como barrar uma gravação atrasada no Postgres. O desenho comum aceita dois líderes por um instante.
- **Uma trava de sessão do Postgres, sem prazo:** a conexão de um nó isolado pode ficar aberta por horas, e a reserva nunca assumiria.
- **Conferir o número da vez em cada gravação:** centenas de consultas mudariam, e a que alguém esquecesse não daria erro nenhum.
- **Tráfego pela prontidão, com só a ativa pronta:** o `PodDisruptionBudget` veria sempre uma réplica fora, e um nó isolado continuaria pronto por cerca de 40 segundos.

## Consequências

- `CP_DATABASE_URL` precisa apontar direto para o Postgres: um PgBouncer no meio troca as conexões, e a barreira deixa de valer. O control plane percebe e não sobe.
- O Postgres fora por mais de 10 segundos derruba a ativa. Quando ele volta, a reserva ainda espera o prazo inteiro: ela não sabe o que aconteceu enquanto não o via.
- Um Postgres com réplica assíncrona pode perder as últimas gravações ao trocar de primário, e a vez com elas. É o mesmo risco que os outros dados já correm.
- Exige Kubernetes 1.30 ou mais novo, pela política de admissão, e o OpenBao: sem o cofre, cada réplica teria os próprios segredos.
- Um pedido que já saiu para um serviço externo antes da queda não volta. É o mesmo caso de uma queda sem reserva.
- O Relay continuou com uma réplica até o [ADR 0062](0062-reserva-do-relay.md).
