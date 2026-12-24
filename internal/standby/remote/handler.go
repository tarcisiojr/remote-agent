package remote

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"remote-agents/internal/standby"
)

// Books é o registro da vez, com os acessos cortados.
type Books interface {
	standby.Ledger
	// Cuts devolve os cortes que ainda importam, ou só os do último prazo da vez.
	Cuts(ctx context.Context, recent bool) (map[string]time.Time, error)
}

// Handler atende a vez para quem tem o token.
type Handler struct {
	Books Books
	Token string
	// Clear confere, antes de alguém tomar a vez, se não há no ar quem não a conhece.
	Clear func(ctx context.Context) error
	Log   *slog.Logger
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if h.Token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(h.Token)) != 1 {
		answer(w, http.StatusUnauthorized, reply{Error: "não autorizado"})
		return
	}
	var req request
	if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&req) != nil || !req.valid() {
		answer(w, http.StatusBadRequest, reply{Error: "pedido inválido"})
		return
	}
	// Quem pediu pode já ter a resposta de outra réplica: cortar a consulta ao banco no meio
	// custaria a conexão. Uma operação atrasada não estraga nada.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), patience)
	defer cancel()
	out, err := h.do(ctx, req)
	var refused unclear
	switch {
	case errors.Is(err, standby.ErrLost):
		answer(w, http.StatusConflict, reply{Error: err.Error()})
	case errors.As(err, &refused):
		answer(w, http.StatusServiceUnavailable, reply{Error: err.Error()})
	case err != nil:
		h.Log.WarnContext(r.Context(), "a vez do Relay não foi atendida", "operacao", req.Op, "erro", err)
		answer(w, http.StatusServiceUnavailable, reply{Error: "o registro da vez não respondeu"})
	default:
		answer(w, http.StatusOK, out)
	}
}

// valid confere quem pede: o id vira o endereço para onde o tráfego vai.
func (r request) valid() bool {
	id := r.ID
	switch r.Op {
	case opRenew, opRelease:
		id = r.Turn.Holder
	case opWatch, opTake:
	default:
		return false
	}
	_, _, ok := ParseHolder(id)
	return ok
}

// unclear é o motivo de a vez não poder ser tomada agora. Pode sair na resposta.
type unclear struct{ error }

func (h *Handler) do(ctx context.Context, req request) (out reply, err error) {
	switch req.Op {
	case opWatch:
		out.Turn, out.Ahead, err = h.Books.Watch(ctx, req.ID, req.Ready)
		return out, err
	case opTake:
		if err := h.Clear(ctx); err != nil {
			return out, unclear{err}
		}
		out.Turn, err = h.Books.Take(ctx, req.Turn, req.ID)
	case opRenew:
		out.Reserves, err = h.Books.Renew(ctx, req.Turn)
	default:
		return out, h.Books.Release(ctx, req.Turn)
	}
	if err == nil {
		out.Cuts, err = h.Books.Cuts(ctx, req.Op == opRenew)
	}
	return out, err
}

func answer(w http.ResponseWriter, status int, body reply) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
