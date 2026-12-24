package editorcli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strings"
	"time"
)

const (
	// checkTimeout cobre um Match exec da pessoa que demore.
	checkTimeout = 20 * time.Second
	// checking marca o ssh da conferência. Se um Match exec da pessoa abrir outra sandbox, o
	// proxy dela não confere de novo, e o laço não começa.
	checking = "RA_EDITOR_CHECKING"
)

// adding são as opções que o ssh soma de todos os blocos, ou que o nosso não tem como desligar:
// cada uma entregaria algo da máquina da pessoa a uma sandbox hostil.
var adding = map[string]string{
	"remoteforward": "RemoteForward", "localforward": "LocalForward", "dynamicforward": "DynamicForward",
	"sendenv": "SendEnv", "setenv": "SetEnv", "gssapikeyexchange": "GSSAPIKeyExchange",
}

// ours são os valores que o nosso bloco dá. Outro valor quer dizer que ele não veio antes.
var ours = map[string][]string{
	"forwardagent": {"no"}, "forwardx11": {"no"}, "tunnel": {"false", "no"}, "permitlocalcommand": {"no"}, "remotecommand": {"none"},
	"pubkeyauthentication": {"false", "no"}, "passwordauthentication": {"no"}, "kbdinteractiveauthentication": {"no"}, "gssapiauthentication": {"no"},
	"hostbasedauthentication": {"no"}, "controlmaster": {"false", "no"}, "controlpersist": {"no"},
}

// checkConfig recusa o acesso se a configuração do ssh entregaria algo desta máquina à sandbox.
// Quem lê a configuração é o próprio ssh (ssh -G), que não abre conexão nem chama o
// ProxyCommand. Ele roda os Match exec da pessoa, como já roda ao abrir o mesmo endereço.
//
// O que veio na linha de comando não aparece aqui, de propósito: o editor usa o -D e o -L dele.
func (a *App) checkConfig(ctx context.Context, name string) error {
	if os.Getenv(checking) != "" {
		return errors.New("a configuração do ssh abre uma sandbox enquanto é conferida; tire o ssh do Match exec")
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	args := []string{"-G", name}
	// O ssh lê a pasta da conta, e não a HOME. Se são duas, quem o chama passa este arquivo.
	if me, err := user.Current(); err == nil && me.HomeDir != a.store.home {
		args = []string{"-G", "-F", a.store.personal(), name}
	}
	cmd := exec.CommandContext(ctx, "ssh", args...) // sem a entrada, que no proxy é a conversa do SSH
	cmd.Env, cmd.WaitDelay = append(os.Environ(), checking+"=1"), time.Second
	var wrong bytes.Buffer
	cmd.Stderr = &wrong
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("não deu para conferir a configuração do ssh, e sem isso nada abre: %w %s", err, printable(wrong.String()))
	}
	return refuseConfig(string(out), name)
}

// refuseConfig lê a saída do ssh -G.
func refuseConfig(out, name string) error {
	var lines []string
	included := false
	for line := range strings.Lines(out) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		key = strings.ToLower(key)
		if key == "proxycommand" {
			included = strings.HasSuffix(value, " proxy "+name)
		}
		if want, ok := ours[key]; ok && !slices.Contains(want, value) {
			included = false
			break
		}
		option, ok := adding[key]
		if !ok || harmless(key, value) {
			continue
		}
		if key == "setenv" { // o valor pode ser um segredo
			value, _, _ = strings.Cut(value, "=")
			value += "=…"
		}
		lines = append(lines, "  "+option+" "+printable(value))
	}
	if !included {
		return errors.New("a configuração do ssh não usa as proteções do ra-editor: a linha Include dele precisa ser a primeira de ~/.ssh/config. Tire-a de onde está e rode o connect de novo")
	}
	if len(lines) == 0 {
		return nil
	}
	return fmt.Errorf(`a sua configuração do ssh entregaria algo desta máquina à sandbox:

%s

Estas linhas estão em ~/.ssh/config, num arquivo que ele inclui ou em /etc/ssh/ssh_config. Tire-as ou, se estão num "Host *", troque-o por:

  Host * !ra-*

Depois, abra de novo. O acesso continua valendo`, strings.Join(lines, "\n"))
}

// harmless diz se a opção não entrega nada: das variáveis, só o idioma e o tipo do terminal.
func harmless(key, value string) bool {
	switch key {
	case "gssapikeyexchange":
		return value == "no"
	case "sendenv", "setenv":
	default:
		return false
	}
	name, _, _ := strings.Cut(value, "=")
	return name == "LANG" || strings.HasPrefix(name, "LC_") || name == "TERM" || name == "COLORTERM"
}
