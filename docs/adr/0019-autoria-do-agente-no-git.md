# 0019 — O git diz o que o agente fez, sozinho ou com a pessoa

- **Status:** Aceito; ampliado pela [ADR 0022](0022-contas-de-codigo-do-time.md), em que a marca é obrigatória com a conta do time, e pela [ADR 0023](0023-politicas-de-seguranca.md), que tornou ajustáveis as opções de push
- **Data:** 2026-12-22

## Contexto

O agente usa a conta de git do dono da sandbox. No repositório, um commit dele é igual a um da pessoa, e quem revisa não sabe se alguém acompanhou o trabalho. Uma conta de robô resolveria a primeira parte, mas não a segunda, e pediria credenciais que nem todo servidor deixa criar.

## Decisão

- **Três casos:** a pessoa (sem marca), o agente assistido (sessão aberta por ela) e o agente autônomo (sessão aberta por gatilho, agendamento ou evento, com o que acionou e quem autorizou).
- **O control plane decide o modo pela abertura da sessão** e o guarda por sessão. Não muda se a pessoa entrar depois: digitar no terminal não prova quem conduziu. A exceção é outra pessoa a quem o dono [deu o controle](0034-conduzir-a-sessao.md): ela digita por um canal próprio, e a marca passa a dizer o nome dela, sem mudar o modo. Uma sessão aberta pelo agente herda o de quem a pediu. Sem registro, vale a origem da sandbox.
- **O que se garante é a origem, não a sessão.** Quem diz de qual sessão veio um pedido é a sandbox. A auditoria registra sempre a tarefa que abriu a sandbox, que o servidor sabe sozinho, e só depois a sessão informada; o rodapé assistido diz quando a sandbox é de uma tarefa.
- **O autor do commit continua o dono.** A marca são trailers do git, acrescentados pelo `git` da sandbox, que já é o `agentd`. Assim os hooks do repositório e do husky seguem funcionando, e um `--amend` não repete as linhas: troca as de outra sessão. A marca nunca muda o resultado do git. Ele confere a mensagem antes (`-m`, `-F`, o editor), e na dúvida o commit sai sem marca.
- **O rodapé do MR e do comentário é composto pelo servidor**, num só lugar (`internal/controlplane/authorship`), que também filtra do texto do agente o que o esconderia ou imitaria. O filtro cobre o que se conhece do Markdown e do HTML; não caça letras parecidas. A marca invisível passou a valer só como última linha: antes, uma pessoa que citasse o agente era ignorada.
- **Todo pedido de push vai para a auditoria com branches, commits e origem**, lidos do começo dele. A leitura tem limite, não guarda os objetos e registra a tentativa, não o aceite.
- **Numa sandbox de tarefa, das opções de push só passa `ci.skip`**, e o push que não se consegue ler é recusado. Com `merge_request.*` o GitLab abre e até aceita um MR sem passar pela plataforma, e ele aceita o nome escrito de vários jeitos: uma lista do que é proibido sempre deixaria um de fora. A pessoa, na sandbox dela, pode usar todas. Não é uma opção da política: como o push só no repositório da sandbox, é parte de o trabalho sozinho terminar num MR em rascunho.
- **Ligado por padrão, ajustável por parte** pela organização, que diz se o time pode mudar. O link da sessão, que mostra o endereço da plataforma, entrou na mesma política.

## Alternativas consideradas

- **Trocar o autor ou o committer do commit:** o servidor deixaria de ligar o commit à pessoa, e regras que exigem autor conhecido recusariam o push.
- **Hook `prepare-commit-msg` ou `core.hooksPath` da plataforma:** disputa o lugar com o husky e os hooks do repositório.
- **Reescrever os commits no push:** mudaria os identificadores depois que o agente e o CI já os viram.
- **Recusar o push com commit sem marca:** avaliado e não feito. Exigiria ler o pacote de objetos no caminho do push, que hoje passa sem ser guardado. Recusaria também merges, rebases e commits de outras pessoas trazidos para o branch, que legitimamente não têm marca. E não provaria nada: quem quer enganar escreve a linha à mão. Quem precisar de prova deve usar o `git.push` da auditoria ou commits assinados.
- **Detectar se a pessoa digitou na sessão:** o terminal recebe também o texto da plataforma e comentários repassados. Um palpite errado seria pior que uma regra simples.

## Consequências

- A mensagem dos commits e o texto de MRs e comentários do agente mudam ao atualizar. Quem não quer desliga antes de abrir novas sessões.
- A marca do commit é informação, não prova. O [guia](../operations/autoria-no-git.md) diz o que é garantido e o que fica sem marca.
- Um lugar novo que publique com a conta da pessoa em nome do agente precisa compor o texto pelo pacote `authorship`, e abrir sessões por `Service.OpenSession`.
- Um agente novo não precisa de nada: o nome vem do catálogo e a marca não depende do cliente.
