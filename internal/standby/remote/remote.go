// Package remote leva a vez a quem não alcança o registro dela (ADR 0062): o Relay a disputa
// por qualquer réplica do control plane, a que atende ou a que espera. As operações são
// trocas atômicas no registro, então não importa qual delas leva o pedido, nem se ele chega
// atrasado ou duas vezes.
package remote

import (
	"net/netip"
	"regexp"
	"strings"
	"time"

	"remote-agents/internal/standby"
)

// Path é a rota interna do control plane que atende a vez do Relay.
const Path = "/internal/relay/turn"

// maxBody limita os pedidos, e maxReply, as respostas, que levam os cortes de um dia.
const (
	maxBody  = 4 << 10
	maxReply = 16 << 20
)

// Operações sobre a vez.
const (
	opWatch   = "watch"
	opTake    = "take"
	opRenew   = "renew"
	opRelease = "release"
)

type request struct {
	Op    string       `json:"op"`
	ID    string       `json:"id,omitempty"`
	Ready bool         `json:"ready,omitempty"`
	Turn  standby.Turn `json:"turn"`
}

type reply struct {
	Turn     standby.Turn `json:"turn"`
	Ahead    int          `json:"ahead,omitempty"`
	Reserves int          `json:"reserves,omitempty"`
	// Cuts são os acessos cortados, por sandbox: até quando os tokens não valem.
	Cuts map[string]time.Time `json:"cuts,omitempty"`
	// Error diz por que não deu, com o status fora de 200.
	Error string `json:"error,omitempty"`
}

var podName = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)

// Holder é o id de uma réplica: o pod, o endereço dele e um sorteio, porque um pod pode
// ter mais de uma partida.
func Holder(pod, ip, nonce string) string { return pod + "/" + ip + "/" + nonce }

// ParseHolder lê o pod e o endereço de um id; ok é falso se não há ninguém na vez.
func ParseHolder(id string) (pod string, ip netip.Addr, ok bool) {
	parts := strings.Split(id, "/")
	if len(parts) != 3 || !podName.MatchString(parts[0]) {
		return "", ip, false
	}
	ip, err := netip.ParseAddr(parts[1])
	return parts[0], ip, err == nil && ip.Zone() == ""
}
