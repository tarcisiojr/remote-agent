package api

import (
	"fmt"
	"net/http"

	cp "remote-agents/internal/controlplane"
)

// endedLogins diz quantos logins foram encerrados.
type endedLogins struct {
	Ended int `json:"ended"`
}

// loginToken é o cookie do pedido. As rotas daqui só atendem o navegador: User já o exigiu.
func loginToken(r *http.Request) string { return valueOf(r.Cookie(sessionCookie)) }

func (s *Server) handlePlaces(w http.ResponseWriter, r *http.Request) {
	places, err := s.sessions.Places(r.Context(), UserFrom(r), loginToken(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, placeList, places)
}

func (s *Server) handleEndPlace(w http.ResponseWriter, r *http.Request) {
	if err := s.sessions.EndPlace(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleEndPlaces(w http.ResponseWriter, r *http.Request) {
	keep := ""
	switch others := r.URL.Query().Get("others"); others {
	case "true":
		keep = loginToken(r)
	case "", "false":
	default:
		writeDomainError(w, fmt.Errorf("%w: others é true ou false", cp.ErrInvalidInput))
		return
	}
	if err := s.sessions.EndPlaces(r.Context(), UserFrom(r), keep); err != nil {
		writeDomainError(w, err)
		return
	}
	out := loggedOut{}
	if keep == "" {
		// Sair daqui e continuar no provedor deixaria a próxima pessoa entrar sem senha.
		out.LogoutURL = s.logoutURL(UserFrom(r))
		s.setCookie(w, sessionCookie, "", -1)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleEndPerson(w http.ResponseWriter, r *http.Request) {
	n, err := s.sessions.EndPerson(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, endedLogins{n})
}

func (s *Server) handleLoginTime(w http.ResponseWriter, r *http.Request) {
	left, err := s.sessions.Time(r.Context(), loginToken(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, left)
}

func (s *Server) handleLoginUsed(w http.ResponseWriter, r *http.Request) {
	left, err := s.sessions.Used(r.Context(), loginToken(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, left)
}
