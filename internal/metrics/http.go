package metrics

import (
	"net/http"
	"strconv"
	"sync"

	"github.com/prometheus/client_golang/prometheus"

	"remote-agents/internal/httpwatch"
)

// maxRoutes é uma trava: as rotas vêm do código, e nenhum processo tem tantas.
// Se um dia o padrão trouxer algo do pedido, as séries param de crescer aqui.
const maxRoutes = 250

var (
	httpBuckets = []float64{.01, .05, .1, .25, .5, 1, 2.5, 5, 10, 30}
	methods     = []string{
		http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
	}
)

// HTTP mede os pedidos de um servidor: quantos, com que resultado e em quanto
// tempo. O WebSocket é contado sem a duração, que é a da conexão.
func (r *Registry) HTTP() httpwatch.Observer {
	// As rotas aceitas são as que já apareceram, até o limite.
	routes := &routeSet{seen: map[string]bool{}}
	total := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: prefix + "http_requests_total", Help: "Pedidos HTTP atendidos, por rota, método e classe do status.",
	}, []string{"route", "method", "status"})
	took := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: prefix + "http_request_duration_seconds", Help: "Duração dos pedidos HTTP, sem os WebSockets.", Buckets: httpBuckets,
	}, []string{"route", "method"})
	r.add.MustRegister(total, took)
	method := Label{"method", methods}
	return func(e httpwatch.Exchange) {
		route, verb := routes.accept(e.Route), method.accept(e.Method)
		total.WithLabelValues(route, verb, strconv.Itoa(e.Status/100)+"xx").Inc()
		if !e.Upgraded {
			took.WithLabelValues(route, verb).Observe(e.Took.Seconds())
		}
	}
}

type routeSet struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (s *routeSet) accept(route string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if route == "" || !s.seen[route] && len(s.seen) >= maxRoutes {
		return Other
	}
	s.seen[route] = true
	return route
}
