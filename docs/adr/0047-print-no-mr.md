# 0047 — O print do navegador no MR ou PR

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O agente tira prints da aplicação, e só o dono os vê, por poucos dias ([ADR 0036](0036-navegador-da-sandbox.md)). Quem revisa o MR quer ver a tela, e hoje o dono baixa a imagem e a anexa à mão. Numa tarefa aberta por uma issue, às vezes ninguém abre a sessão.

Publicar é mostrar a mais gente, e não tem volta: a imagem fica no servidor de código, fora do prazo e do acesso da plataforma. E uma imagem pode ter um segredo ou o dado de alguém, que nenhum filtro garante achar.

## Decisão

- **O print continua só do dono e com prazo.** Publicar envia uma cópia; a permissão de ver o original não muda, nem para quem administra.
- **O dono publica pela sessão, depois de ver** a imagem inteira, o MR, a conta que assina e quem poderá vê-la. O pedido repete quem veria a imagem: se o repositório mudou de visibilidade nesse meio-tempo, nada sai.
- **O agente só publica sozinho com duas chaves ligadas:** a do gatilho e a regra `sandbox.publishPrints`, da organização, que o time só fecha. As duas vêm desligadas, porque ali ninguém olha a imagem antes. A tela do gatilho diz isso a quem o liga. O agente escolhe entre os prints da própria sessão, só no MR aberto do branch da tarefa, e até um limite por MR, de 1 a 10. As duas chaves são conferidas a cada pedido e de novo antes de enviar e de comentar.
- **Quem liga o gatilho lê quem verá as imagens, e o gatilho guarda a resposta.** Se o projeto ficar mais aberto depois, nada sai: a plataforma desliga a opção e avisa o dono, que lê de novo ao religar.
- **A imagem vai pelo envio de arquivos do GitLab** (`POST /projects/:id/uploads`), com a conta que a sandbox já usa, e aparece num comentário.
- **No GitHub não dá, e a tela diz por quê.** A API documentada de comentários só aceita texto. O `gh` ganhou `--attach`, que aceita o OAuth dele e tokens pessoais e não funciona no Enterprise Server. A rota que ele usa não está na documentação da API, e depender dela seria depender de algo que pode mudar sem aviso.
- **O MR vem do servidor de código.** A plataforma procura lá os MRs abertos do branch da tarefa: assim valem também o que o `git push` abriu e o de antes de trocar de sandbox. Para o agente, só esses. Para o dono, os vínculos da sandbox, que o agente também grava, sugerem outros do mesmo projeto. O título, o endereço e o branch são lidos do servidor, e um MR de fork não recebe prints.
- **A imagem é refeita antes de sair:** o tipo é conferido pelo conteúdo, e só os pontos são regravados, sem os metadados. O nome é da plataforma. O texto alternativo é de terceiros, mesmo o do agente: só passam letras, números e pontuação simples, para ele não virar link, menção nem comando.
- **Quem vê é dito pelo pior caso.** Um projeto privado sem a conferência de acesso nos anexos conta como "quem tiver o endereço". Uma visibilidade desconhecida conta como pública.
- **A vez é reservada antes do envio**, na mesma transação que confere se o print ainda existe. Se a plataforma cair antes de comentar, a reserva vence em 10 minutos.
- **O que pode ter saído conta como publicado.** Só uma recusa do servidor devolve a vez e tenta apagar a imagem. Um 502, um 504 ou a falta de resposta não provam nada: a imagem fica, e a vez do agente continua gasta. Depois de 10 minutos, repetir procura o endereço da imagem nos comentários e só comenta se não o achar, com a mesma imagem. Apagar o print não devolve a vez ao agente.
- **Apagar o print, fechar a regra ou desligar o gatilho durante o envio impede o comentário**, e a plataforma tenta retirar a imagem.
- **Tudo fica na auditoria:** quem publicou, se foi o agente, o MR e quem podia ver. Também a imagem que ficou, ou pode ter ficado, no servidor sem comentário.

## Alternativas consideradas

- **Um link da plataforma no comentário:** abriria o print a quem não é dono, ou não abriria para quem revisa.
- **Enviar a imagem ao branch, ou a outro do repositório:** ficaria no histórico do código para sempre.
- **Um filtro de segredos na imagem:** erraria sem avisar e daria uma segurança que não existe.
- **Aprovar cada print do agente:** é o que o dono já faz ao publicar pela sessão.

## Consequências

- **Apagar o print na plataforma não o tira do servidor de código.** No GitLab, só quem é maintainer ou owner do projeto apaga um envio. A tela diz isso antes e depois.
- No GitHub, o dono continua baixando e anexando. A parte de cada servidor fica no adaptador: quando houver uma API documentada, só ele muda.
- Uma pessoa mal-intencionada que engane o agente pode fazê-lo publicar uma tela que ele alcança. O limite, o MR da própria tarefa e as duas chaves reduzem isso, e não eliminam.
- A restauração de um backup desliga a opção nos gatilhos e não traz a lista do que foi publicado.
