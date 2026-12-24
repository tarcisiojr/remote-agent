package telemetry

import (
	"remote-agents/internal/metrics"
	"remote-agents/internal/standby"
)

// Reserve é a conferência de que outra réplica pode assumir, na saúde do control plane.
const Reserve = "standby"

// Turn publica o papel desta réplica. Só existe onde a reserva está ligada: sem ela, a
// série ausente não acusa falta de reserva. lease devolve nil enquanto ela não atende.
func Turn(reg *metrics.Registry, lease func() *standby.Lease) {
	reg.Read([]metrics.Family{
		{Name: "active", Help: "1 na réplica do control plane que atende, 0 na reserva e na que ainda se prepara; ausente sem reserva configurada."},
		{Name: "active_since_timestamp_seconds", Help: "Desde quando esta réplica está na vez; ausente em quem não atende."},
		{Name: "standby_replicas", Help: "Quantas reservas podem assumir agora, contadas por quem está na vez."},
	}, func() []metrics.Sample {
		l := lease()
		if l == nil || !l.Valid() {
			return []metrics.Sample{{Name: "active"}}
		}
		return []metrics.Sample{
			{Name: "active", Value: 1},
			{Name: "active_since_timestamp_seconds", Value: float64(l.Turn.Since.Unix())},
			{Name: "standby_replicas", Value: float64(l.Reserves())},
		}
	})
}
