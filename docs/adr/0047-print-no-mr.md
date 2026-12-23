# 0047 — O print do navegador no MR ou PR

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

O agente tira prints da aplicação, e só o dono os vê, por poucos dias ([ADR 0036](0036-navegador-da-sandbox.md)). Quem revisa o MR quer ver a tela, e hoje o dono baixa a imagem e a anexa à mão. Numa tarefa aberta por uma issue, às vezes ninguém abre a sessão.

Publicar é mostrar a mais gente, e não tem volta: a imagem fica no servidor de código, fora do prazo e do acesso da plataforma. E uma imagem pode ter um segredo ou o dado de alguém, que nenhum filtro garante achar.

## Decisão

- **O print continua só do dono e com prazo.** Publicar envia uma cópia; a permissão de ver o original não muda, nem para quem administra.
- **O dono publica pela sessão, depois de ver** a imagem inteira, o MR, a conta que assina e quem poderá vê-la. O pedido repete quem veria a imagem: se o repositório mudou de visibilidade nesse meio-tempo, nada sai.
- **O agente só publica sozinho com duas chaves ligadas:** a do gatilho e a regra `sandbox.publishPrints`, da organização, que o time só fecha. As duas vêm desligadas, porque ali ninguém olha a imagem antes. A tela do gatilho diz isso a quem o liga. O agente escolhe entre os prints da própria sessão, só no MR aberto do branch da tarefa, e até um limite por MR, de 1 a 10. As duas chaves são conferidas a cada pedido.
- **A imagem vai pelo envio de arquivos do GitLab** (`POST /projects/:id/uploads`), com a conta que a sandbox já usa, e aparece num comentário.
- **No GitHub não dá, e a tela diz por quê.** A API documentada de comentários só aceita texto. O `gh` ganhou `--attach`, mas sem documentar a rota nem os tokens aceitos, e depender dela seria depender de algo que pode mudar sem aviso.
- **O MR vem do servidor de código.** Os vínculos da sandbox, que o agente também grava, só sugerem o número. O título, o endereço e o branch são lidos do servidor, e um MR de fork não recebe prints.
- **A imagem é refeita antes de sair:** o tipo é conferido pelo conteúdo, e só os pontos são regravados, sem os metadados. O nome é da plataforma. O texto alternativo é de terceiros, mesmo o do agente: só passam letras, números e pontuação simples, para ele não virar link, menção nem comando.
- **Quem vê é dito pelo pior caso.** Um projeto privado sem a conferência de acesso nos anexos conta como "quem tiver o endereço". Uma visibilidade desconhecida conta como pública.
- **A vez é reservada antes do envio.** Uma recusa do servidor a devolve e tenta apagar a imagem. Sem resposta, ela fica gasta por 10 minutos: é melhor faltar um comentário que publicar dois. Apagar o print não devolve a vez ao agente.
- **Tudo fica na auditoria:** quem publicou, se foi o agente, o MR e quem podia ver.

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
