# 0057 — Segundo fator no login com senha, e exigência dele no SSO

- **Status:** Aceito
- **Data:** 2026-12-23

## Contexto

A conta com senha da própria plataforma dependia só da senha. Quem a descobre alcança as sandboxes, as contas de código e as variáveis da pessoa, e quem administra pode dar acesso a outros. No SSO, o segundo fator é do provedor, mas a plataforma aceitava o login sem saber se ele houve.

## Decisão

- **Códigos por tempo (TOTP, RFC 6238) primeiro.** Funcionam em qualquer aparelho, sem hardware e sem depender do domínio da instalação, que muda entre ambientes e às vezes nem tem certificado público. Os parâmetros são os que todo aplicativo entende: SHA-1, 6 dígitos e 30 segundos.
- **Chaves de acesso (WebAuthn) ficam para depois.** Resistem a páginas falsas, o que o TOTP não faz, mas são presas ao domínio e pedem um caminho próprio de cadastro e recuperação. O fator já é uma linha própria com `kind`: outro tipo entra sem mudar o login à espera, a regra nem os códigos de recuperação.
- **A senha certa não cria login.** Cria um login à espera, noutro cookie e noutra tabela, com 5 minutos (15 para ligar o fator) e 5 tentativas. Só as rotas que confirmam o código o leem, e só um pedido o termina.
- **O passo aceito fica gravado.** A troca é uma única instrução no banco, que só anda para a frente: dois pedidos com o mesmo código, ou um relógio que voltou, não passam. A janela é de um passo para cada lado.
- **O limite por conta conta só quem acertou a senha.** Um estranho não a gasta. Ele não alcança os códigos de recuperação, que têm 80 bits: há sempre uma saída para a pessoa.
- **A chave fica no cofre; os códigos de recuperação, só como hash.** SHA-256 basta para um valor sorteado de 80 bits.
- **O login guarda se passou pelo segundo fator.** Quando a regra passa a exigir, os logins que não passaram deixam de valer na conferência seguinte, e os tokens de API de quem não tem fator param. Nada é apagado: os tokens voltam quando a pessoa o liga.
- **Quem liga a regra precisa ter o próprio fator.** Senão, seria o primeiro a cair.
- **Mudar o fator pede a senha e o fator atual,** e avisa a pessoa. Ligar e trocar encerram os outros logins.
- **Zerar o de alguém é da administração, e nunca o próprio.** Para o único administrador, há um comando no binário do control plane, que exige o banco e o cofre.
- **No SSO, a prova é o `acr` ou o `amr` do ID token assinado.** Os nomes são de cada provedor, então a lista é de quem administra. `acr_values` vai no pedido, mas é só um pedido. A plataforma não pede um segundo código a quem entra por lá.

## Alternativas consideradas

- **Código por e-mail ou SMS:** a plataforma não envia nenhum dos dois, e ambos são mais fracos.
- **Dar um prazo a quem não tem fator quando a regra muda:** a regra diria "obrigatório" com contas sem fator dentro. Quem administra dá o prazo avisando antes.
- **Apagar os tokens quando a regra passa a exigir:** pararia os scripts de vez, por algo que a pessoa resolve em um minuto.
- **Criar o login e limitá-lo até o código:** toda rota, de hoje e do futuro, teria de lembrar do limite. Sem login, esquecer é seguro.
- **Restaurar os códigos de recuperação do backup:** um já usado voltaria a valer.
- **Desenhar o QR code sem dependência:** são centenas de linhas de correção de erros para manter. O `uqr` é pequeno, sem dependências, com licença MIT e fixado na versão, e roda no navegador: a chave não sai dele.

## Consequências

- No primeiro login depois da regra, ligar o fator prova só a senha. Quem já tem a senha de alguém pode chegar antes. O aviso à pessoa e o guia tratam disso; evitar de vez pediria um segundo canal, que a plataforma não tem.
- O TOTP não protege de uma página falsa que repasse o código na hora.
- O aviso à pessoa depende de ela ter configurado o canal. Sem ele, fica só a auditoria.
- A exigência do SSO vale no login seguinte: os abertos seguem até vencer ou ser encerrados.
- Se o cofre estiver fora do ar, só os códigos de recuperação entram.
