package browser

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// binary é o executável dentro da pasta montada.
const binary = "chromium/chromium-headless-shell"

// loopback são os nomes que o navegador alcança sem o proxy: a aplicação que roda na
// própria sandbox.
var loopback = []string{"localhost", "127.0.0.1", "[::1]"}

// arguments são as opções do Chromium. Tudo o que não é a própria sandbox sai pelo
// proxy, que confere a lista do blueprint e recusa a rede interna.
func arguments(profile, proxy string) []string {
	// Sem proxy configurado, nada sai: o endereço não atende ninguém.
	if proxy == "" {
		proxy = "http://127.0.0.1:9"
	}
	direct := loopback
	if u, err := url.Parse(proxy); err == nil && u.Hostname() != "" {
		direct = append(direct[:len(direct):len(direct)], u.Hostname())
	}
	rules := "MAP * ~NOTFOUND"
	for _, host := range direct {
		rules += " , EXCLUDE " + host
	}
	return []string{
		"--remote-debugging-pipe",
		"--user-data-dir=" + profile,
		// O isolamento interno pede namespaces que o seccomp da sandbox recusa. Quem
		// isola é a sandbox: docs/adr/0036-navegador-da-sandbox.md.
		"--no-sandbox",
		"--proxy-server=" + proxy,
		// <-loopback> tira as exceções de fábrica, que incluem 169.254.0.0/16.
		"--proxy-bypass-list=<-loopback>;" + strings.Join(loopback, ";"),
		// Nenhum nome é resolvido fora do proxy, nem para adiantar uma conexão.
		"--host-resolver-rules=" + rules,
		"--disable-quic",
		"--webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--disable-background-networking", "--disable-component-update", "--disable-domain-reliability",
		"--disable-sync", "--no-pings", "--no-first-run", "--no-default-browser-check", "--disable-extensions",
		"--disable-breakpad", "--disable-gpu", "--mute-audio", "--hide-scrollbars",
		// O /dev/shm de um container tem 64 MB.
		"--disable-dev-shm-usage",
		"--password-store=basic", "--use-mock-keychain",
		"--renderer-process-limit=4", "--js-flags=--max-old-space-size=512",
		"about:blank",
	}
}

// environment é o ambiente do navegador: só o que ele precisa. As variáveis da pessoa e
// as da plataforma ficam de fora.
func environment(dir, profile string) []string {
	return []string{
		"HOME=" + profile, "TMPDIR=" + profile, "XDG_CACHE_HOME=" + filepath.Join(profile, "cache"), "XDG_CONFIG_HOME=" + filepath.Join(profile, "config"),
		"PATH=/usr/bin:/bin", "LANG=C.UTF-8",
		"LD_LIBRARY_PATH=" + filepath.Join(dir, "lib"), "FONTCONFIG_FILE=" + filepath.Join(dir, "etc", "fonts.conf"),
	}
}

// process é o Chromium rodando, com o perfil temporário dele.
type process struct {
	*conn
	cmd     *exec.Cmd
	profile string
	exited  chan struct{}
}

// start abre o navegador com um perfil vazio. O shell só marca o processo como o
// primeiro a sair se a memória acabar, e vira o navegador.
func (b *Browser) start() (*process, error) {
	profile, err := os.MkdirTemp("", "navegador-")
	if err != nil {
		return nil, fmt.Errorf("criando o perfil do navegador: %w", err)
	}
	p := &process{profile: profile, exited: make(chan struct{})}
	if err := p.run(b); err != nil {
		_ = os.RemoveAll(profile)
		return nil, fmt.Errorf("abrindo o navegador: %w", err)
	}
	return p, nil
}

func (p *process) run(b *Browser) error {
	fromUs, toBrowser, err := os.Pipe()
	if err != nil {
		return err
	}
	fromBrowser, toUs, err := os.Pipe()
	if err != nil {
		return errors.Join(err, fromUs.Close(), toBrowser.Close())
	}
	script := `echo 1000 2>/dev/null >/proc/self/oom_score_adj; exec "$0" "$@"`
	p.cmd = exec.Command("/bin/sh", append([]string{"-c", script, filepath.Join(b.Dir, binary)}, arguments(p.profile, b.Proxy)...)...)
	p.cmd.Env = environment(b.Dir, p.profile)
	p.cmd.Dir = p.profile
	p.cmd.ExtraFiles = []*os.File{fromUs, toUs} // 3 e 4, os que o Chromium espera
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = p.cmd.Start()
	_, _ = fromUs.Close(), toUs.Close()
	if err != nil {
		return errors.Join(err, toBrowser.Close(), fromBrowser.Close())
	}
	p.conn = newConn(fromBrowser, toBrowser, b.event)
	go func() {
		_ = p.cmd.Wait()
		p.kill() // os filhos que sobraram
		_, _ = toBrowser.Close(), fromBrowser.Close()
		_ = os.RemoveAll(p.profile)
		close(p.exited)
	}()
	return nil
}

// kill encerra o navegador e os processos dele, que estão num grupo próprio.
func (p *process) kill() { _ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL) }
