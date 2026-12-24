package standby

import (
	"cmp"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"time"
)

// Papéis de uma réplica, na resposta de prontidão.
const (
	RoleActive   = "active"
	RoleReserve  = "standby"
	RoleStarting = "starting" // está na vez e ainda não atende
)

// Status é como a reserva está.
type Status struct {
	Status string `json:"status"`
	Role   string `json:"role"`
}

// Front atende a porta desde que o processo sobe: antes da vez, só diz se está vivo e se
// pode assumir. Ele é o que quem distribui o tráfego vê da reserva.
type Front struct {
	Elector *Elector
	Server  *http.Server // quem o serve, para a parada
	// Health e Ready são os caminhos da saúde e da prontidão; vazios, os do control plane.
	// Com Ready definido, Front responde a prontidão também de quem está na vez.
	Health, Ready string
	// Always são os caminhos atendidos em qualquer papel. Não mude depois de atender.
	Always map[string]http.Handler
	active atomic.Pointer[http.Handler]
	begun  atomic.Bool
}

// Begin diz que esta réplica está na vez e se prepara para atender.
func (f *Front) Begin() { f.begun.Store(true) }

// Serve passa a atender com h.
func (f *Front) Serve(h http.Handler) { f.active.Store(&h) }

// Lease é a vez desta réplica depois que ela começa a atender. Enquanto a réplica se prepara,
// é nil: para quem usa a plataforma, ainda não há ninguém na vez.
func (f *Front) Lease() *Lease {
	if f.active.Load() == nil {
		return nil
	}
	return f.Elector.Lease()
}

func (f *Front) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h := f.Always[r.URL.Path]; h != nil {
		h.ServeHTTP(w, r)
		return
	}
	h := f.active.Load()
	if h != nil && (f.Ready == "" || r.URL.Path != f.Ready) {
		(*h).ServeHTTP(w, r)
		return
	}
	switch r.URL.Path {
	case cmp.Or(f.Health, "/api/healthz"):
		_, _ = w.Write([]byte("ok"))
	case cmp.Or(f.Ready, "/api/readyz"):
		out, code := Status{"ok", RoleReserve}, http.StatusOK
		if h != nil {
			out.Role = RoleActive
		} else if f.begun.Load() {
			out = Status{"unavailable", RoleStarting}
		} else if !f.Elector.Ready() {
			out.Status = "unavailable"
		}
		if out.Status == "ok" {
			f.Elector.probed.Store(true)
		} else {
			code = http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(out)
	default:
		// Quem reusa a conexão ficaria preso a esta réplica, mesmo com o Service já apontando
		// para a que assumiu.
		w.Header().Set("Connection", "close")
		w.Header().Set("Retry-After", "2")
		http.Error(w, "esta réplica está de reserva", http.StatusServiceUnavailable)
	}
}

// stale é depois de quanto tempo sem ver a vez a reserva deixa de estar pronta.
func (e *Elector) stale() time.Duration { return e.TTL }

// Ready diz se esta réplica podia assumir na última consulta.
func (e *Elector) Ready() bool {
	at := e.watched.Load()
	return at != nil && e.now().AtLeast(*at) < e.stale()
}
