package webhooks

import (
	"errors"
	"net/netip"
	"syscall"

	"remote-agents/internal/netguard"
)

// errAddress é a recusa de um endereço. O texto não sai daqui: quem criou o
// webhook lê o mesmo motivo de um nome que não existe.
var errAddress = errors.New("endereço de rede não permitido")

// Guard decide a que endereços de rede um webhook chega. O valor zero só
// deixa passar os da internet.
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

// control recusa a conexão já com o IP escolhido, depois do DNS: um nome que
// muda de endereço entre a conferência e a conexão não passa.
func (g Guard) control(_, address string, _ syscall.RawConn) error {
	to, err := netip.ParseAddrPort(address)
	if err != nil || !g.Allows(to.Addr()) {
		return errAddress
	}
	return nil
}
