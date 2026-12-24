# Gravar sessões

Uma gravação guarda o que apareceu no terminal de uma sessão, com o tempo, para você rever depois, mesmo que a sandbox já tenha sido apagada. **Só quem gravou a vê.** Quem administra sabe que ela existe, e não a abre.

**Vem desligado.** Um administrador liga **Gravar sessões**, em **Configurações → Segurança**, e cada time pode desligar para as sandboxes dele. Ligada a regra, nada é gravado sozinho: cada pessoa escolhe, em cada sessão.

## Gravar

1. Abra a sessão e clique em **Gravar**, no cabeçalho. Em telas estreitas, está no menu **…**.
2. Leia o que fica guardado e clique em **Começar a gravar**.

Enquanto grava, uma faixa acima do terminal diz **Gravando esta sessão**, com o botão **Parar de gravar**. Só uma gravação por sessão acontece de cada vez.

**Quem acompanha a sessão é avisado**, na mesma hora: a tela da pessoa diz que você está gravando, do começo ao fim. Quem entra no meio lê o aviso antes de ver a tela. Se não der para avisar alguém, a tela dessa pessoa fecha e abre de novo, já com o aviso. Quem está com a página aberta desde antes de a plataforma ter este recurso não veria o aviso: a tela fecha e pede para recarregar a página.

## O que entra na gravação

- **A saída do terminal**, com o tempo de cada trecho e as mudanças de tamanho da tela, e a tela como estava quando você começou.
- **Não entram as teclas.** Mas o terminal costuma mostrar o que se digita: o que apareceu na tela, inclusive digitado por alguém a quem você [deu o controle](compartilhar-sessao.md#dar-o-controle), está na gravação. Uma senha pedida por um programa que não a mostra não entra.
- Não entram anexos, mudanças, o preview nem o que foi copiado para a área de transferência.

### Senhas e chaves

Antes de gravar, a plataforma troca por `*` os valores que ela conhece: as variáveis que a sandbox recebeu, as suas, as dos seus times que parecem segredo, e os tokens com formato conhecido, como os do GitLab, do GitHub e das chaves de API. Funciona também quando o valor chega em pedaços, com uma cor no meio, em base64 ou quebrado em várias linhas.

**Isso não pega tudo.** Podem ficar na gravação:

- uma senha ou chave que a plataforma não conhece e que não tem um formato conhecido, como a de um banco de dados lida de um arquivo;
- um valor com menos de 6 letras;
- um valor cortado: `S3nha-do-Banc`, sem o fim, fica legível, e de um valor longo podem sobrar até 15 letras de cada ponta;
- um valor codificado de outro jeito, como em hexadecimal, invertido, comprimido ou em base64 junto com outro texto;
- um valor ou token com outra coisa desenhada no meio dele, como a borda de uma moldura;
- `password=…` ou `senha: …`, com um valor que a plataforma não conhece: só nomes em maiúsculas seguidos de `=`, como `DB_PASSWORD=`, são tratados como segredo;
- o tamanho do valor: a quantidade de `*` é a mesma.

Trate a gravação como a própria tela. Se um segredo apareceu nela, troque-o e apague a gravação.

**Na dúvida, a plataforma apaga a mais.** Um valor comum de uma variável, como `production`, também vira `*`. A primeira palavra da linha seguinte à de um token pode sumir junto, porque poderia ser a continuação dele. E, se você grava mais de uma sandbox, cada gravação apaga os valores das outras.

## Rever, baixar e apagar

Em **Configurações → Gravações** estão as suas, da mais nova para a mais antiga, com a duração, o tamanho, quando some e por que parou.

- **Ver** abre o reprodutor: tocar e pausar, ir a um ponto, mudar a velocidade (de 0,5 a 8 vezes) e **Pular o tempo parado**, que reduz cada pausa a um segundo. Pelo teclado, as setas andam 5 segundos na barra.
- **Baixar** entrega um arquivo `.cast`, no formato aberto [asciicast v2](https://docs.asciinema.org/manual/asciicast/v2/), que o `asciinema play` também toca. **O arquivo sai sem cifra**, e a plataforma não tem como apagá-lo depois.
- **Apagar** vale na hora e não tem volta. Apagar uma em andamento também a para.

O reprodutor não abre links, não muda o título da janela nem a área de transferência, e não envia nada à sandbox.

**Uma gravação não prova o que aconteceu.** A tela vem da sandbox, e o que roda nela pode mostrar o que quiser. Para saber quem fez o quê na plataforma, use a [auditoria](auditoria.md).

## Quando a gravação para

| O que acontece | O que fica |
|---|---|
| Você clica em **Parar de gravar** | O que foi gravado |
| A sessão ou a sandbox acaba, ou a sandbox é suspensa | O que foi gravado, até o prazo |
| A gravação chega ao tamanho máximo | O que foi gravado. Dá para começar outra |
| Suas gravações somam o limite por pessoa | O que foi gravado. Para gravar de novo, apague alguma |
| O espaço da plataforma acaba | O que foi gravado. Fale com quem administra |
| Os valores das variáveis passam do que dá para procurar | O que foi gravado antes. Sem procurá-los, a plataforma não grava |
| A organização ou o time desliga a regra, ou a sandbox muda de time | O que foi gravado, até o prazo |
| A plataforma perde o contato com a sessão, com o cofre ou com o banco por tempo demais, ou não consegue guardar um trecho | O que chegou antes. Ela não continua depois de um trecho perdido |

Um aviso diz o motivo. A gravação nunca atrasa nem fecha o terminal: ela lê uma cópia da tela, como quem acompanha. Se a sessão mostra coisa demais por muito tempo, é a gravação que perde trechos e volta com a tela do momento.

Reiniciar a plataforma não encerra a gravação: ela continua quando a sandbox reconecta, sem o trecho em que esteve fora. Uma queda perde até uns 5 segundos.

## As regras

Em **Configurações → Segurança**, na organização. O time só pode desligar e diminuir.

| Regra | Campo | Valores | De fábrica |
|---|---|---|---|
| Gravar sessões | `recording.enabled` | `true`, `false` | `false` |
| Prazo das gravações, em dias | `recording.keepDays` | 1 a 365 | 30 |
| Tamanho de cada gravação, em MB | `recording.sessionMB` | 1 a 100 | 20 |
| Espaço de cada pessoa, em MB | `recording.personMB` | 10 a 2000 | 200 |

- **O prazo conta do começo da gravação.** Diminuí-lo vale também para as que já existem, e apaga na hora as que passaram dele. Aumentá-lo só vale para as próximas: ninguém guarda por mais tempo o que a pessoa gravou com um prazo menor.
- **O tamanho é o do arquivo `.cast`.** No banco ele fica comprimido, e ocupa menos.
- Vale a regra do time da sandbox. Uma que juntou o trabalho de mais de um time não pode ser gravada, como não pode ser compartilhada.

## Para quem administra

Em **Configurações → Retenção de dados**, a lista **Gravações de sessões** diz de quem é cada uma, quando começou, quanto dura e ocupa e quando some. A lista **não diz de que sandbox nem de que sessão é**, e não há como abrir uma gravação, nem pela API. Para apagar antes, diminua o prazo. A [auditoria](#auditoria) diz a sandbox e a sessão, como já diz de quem começa uma.

**Precisa do cofre de segredos.** Sem o OpenBao configurado, ninguém grava, e o painel diz o motivo.

**Variáveis demais.** A procura dos valores usa até 64 MB de memória por pessoa que grava e 96 MB no total. O máximo de variáveis de uma pessoa e de três times, com 8 KB cada, usa menos de 30 MB. Quem passar disso não consegue gravar, com o motivo na tela.

**O espaço total** é da instalação: `CP_RECORDINGS_MAX_MB` (`recordings.maxMB` no Helm), 10240 (10 GB) de fábrica, e `0` não limita. As gravações ficam no Postgres: conte com esse espaço no disco dele.

### Onde fica e quem consegue ler

O conteúdo fica no Postgres, comprimido e cifrado com AES-256-GCM. Cada gravação tem uma chave própria, e essa chave é cifrada por outra, que só existe no cofre. Quem tem só uma cópia do banco não lê o que foi gravado; lê de quem é, a data, o título da sandbox e o nome da sessão. **Quem opera a instalação e tem o banco e o cofre consegue:** nenhuma cifra do lado do servidor impede isso.

### O que acontece quando…

| Situação | A gravação |
|---|---|
| A sandbox é apagada | Fica, até o prazo |
| A pessoa [passa o trabalho adiante](compartilhar-sessao.md#passar-adiante) | Continua só com quem gravou |
| A pessoa sai do time | Continua com ela |
| A pessoa é bloqueada ou deixa de operar agentes | Para. Fica guardada até o prazo, e ninguém a abre no lugar da pessoa. Bloqueada, ela não entra; sem operar agentes, ainda lista e apaga as suas |
| A conta é apagada | Some junto |
| Um [backup](backup.md) é restaurado | Nenhuma volta: a cópia não leva gravações, para uma apagada ou vencida não reaparecer |

### Auditoria

`recording.start`, `recording.stop`, `recording.view`, `recording.download`, `recording.delete` e `recording.expire`. Cada registro traz a pessoa, a sandbox, o nome da sessão e o id da gravação; o de parar, também o motivo, a duração e o tamanho. **Quem lê a auditoria sabe, então, em que sandbox e sessão cada pessoa gravou, e quando.** Nada diz o que a tela mostrou.

## O que ainda não foi testado

Os testes usam uma plataforma descartável com um agente simulado. **Não foi medido** com muita gente gravando ao mesmo tempo, nem com a interface de cada agente homologado de verdade, que redesenha a tela a cada tecla. Ligue primeiro para um grupo pequeno e acompanhe o tamanho em **Retenção de dados**.
