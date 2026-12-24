package telemetry

// Conferências da vez, na saúde do control plane: as duas primeiras, de que outra réplica
// pode assumir.
const (
	Reserve      = "standby"
	RelayReserve = "relay_standby"
	// RelayRoute confere se o tráfego das sandboxes vai para o Relay que está na vez.
	RelayRoute = "relay_route"
)
