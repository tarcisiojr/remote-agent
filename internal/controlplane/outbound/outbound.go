// Package outbound faz os pedidos do control plane a endereços que as pessoas escolhem,
// como os webhooks e os servidores MCP, sem que eles cheguem à rede de dentro.
package outbound

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"

	"remote-agents/internal/netguard"
	"remote-agents/internal/standby"
)

// ErrAddress é a recusa de um endereço. O texto não sai daqui: quem escolheu o destino lê o
// mesmo motivo de um nome que não existe.
var ErrAddress = errors.New("endereço de rede não permitido")

const maxReplyHeader = 16 << 10

// Guard decide a que endereços de rede um pedido chega. O valor zero só deixa passar os da
// internet.
type Guard struct {
	allowed netguard.Ranges
}

// NewGuard lê as exceções da instalação: faixas internas separadas por vírgula.
func NewGuard(cidrs string) (Guard, error) {
	allowed, err := netguard.ParseRanges(cidrs)
	return Guard{allowed: allowed}, err
}

// Allows diz se o endereço pode ser alcançado.
func (g Guard) Allows(addr netip.Addr) bool {
	addr = addr.Unmap() // ::ffff:10.0.0.1 é 10.0.0.1
	return !netguard.Never(addr) && (g.allowed.Contains(addr) || netguard.Internet(addr))
}

// AllowsHost recusa cedo o destino escrito como um IP proibido. O nome só se confere ao
// conectar.
func (g Guard) AllowsHost(host string) bool {
	addr, err := netip.ParseAddr(host)
	return err != nil || g.Allows(addr)
}

// control recusa a conexão já com o IP escolhido, depois do DNS: um nome que
// muda de endereço entre a conferência e a conexão não passa.
func (g Guard) control(_, address string, _ syscall.RawConn) error {
	to, err := netip.ParseAddrPort(address)
	if err != nil || !g.Allows(to.Addr()) {
		return ErrAddress
	}
	return nil
}

// Transport lê a configuração da instalação: as faixas internas liberadas e o proxy de
// saída, os dois opcionais; cidrsEnv e proxyEnv são as variáveis de onde vieram, para o
// erro. As variáveis HTTP_PROXY do ambiente não valem aqui. Com um proxy, é ele quem
// resolve os nomes e chega aos destinos, e portanto quem precisa barrar os endereços
// internos; daqui, só dá para recusar o destino escrito como IP.
func Transport(cidrsEnv, cidrs, proxyEnv, proxy string) (Guard, *http.Transport, error) {
	guard, err := NewGuard(cidrs)
	if err != nil {
		return guard, nil, fmt.Errorf("%s: %w", cidrsEnv, err)
	}
	transport := &http.Transport{
		DialContext:            (&net.Dialer{Control: guard.control}).DialContext,
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: maxReplyHeader,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
	}
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return guard, nil, fmt.Errorf("%s precisa ser um endereço http:// ou https://", proxyEnv) // sem o valor: pode ter senha
		}
		// A conexão é só com o proxy, que costuma estar na rede de dentro.
		transport.Proxy, transport.DialContext = http.ProxyURL(u), (&net.Dialer{}).DialContext
	}
	return guard, transport, nil
}

// WrapDial troca como transport conecta. A trava de endereço, que fica no fim da conexão,
// continua valendo.
func WrapDial(transport *http.Transport, wrap func(standby.Dial) standby.Dial) {
	transport.DialContext = wrap(transport.DialContext)
}

// NoRedirect não segue redirecionamentos: um deles poderia levar para dentro, e levaria o
// corpo e as credenciais junto.
func NoRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Failure é por que um pedido não teve resposta, numa lista fixa.
type Failure int

// Motivos. BadAddress é o mesmo para o nome que não existe e para o endereço recusado.
const (
	NoAnswer Failure = iota
	BadAddress
	BadTLS
)

// Why escolhe o motivo. O erro original traz o endereço do destino, que pode ter uma
// credencial: não vai nem para os registros.
func Why(err error) Failure {
	var dns *net.DNSError
	var certificate *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	switch {
	case errors.Is(err, ErrAddress), errors.As(err, &dns):
		return BadAddress
	case errors.As(err, &certificate), errors.As(err, &record), errors.As(err, &alert), errors.Is(err, http.ErrSchemeMismatch):
		return BadTLS
	}
	return NoAnswer
}
