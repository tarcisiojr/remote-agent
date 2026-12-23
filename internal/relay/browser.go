package relay

import (
	"encoding/json"
	"net/http"
	"time"

	"remote-agents/internal/protocol"
)

const (
	// maxBrowserBody comporta o maior texto a digitar com escapes.
	maxBrowserBody = 8*protocol.MaxBrowserInput + 16<<10
	// browserSlack é o tempo do caminho até a sandbox, além do da ação.
	browserSlack = 5 * time.Second
)

// handleBrowser pede uma ação no navegador da sandbox, na página de ?session=. O que a
// página mostrou vai como veio do agentd.
func (s *Server) handleBrowser(w http.ResponseWriter, r *http.Request) {
	var req protocol.BrowserRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBrowserBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "informe a ação do navegador")
		return
	}
	msg, err := protocol.NewBrowser("x", r.URL.Query().Get("session"), req)
	if err == nil {
		err = msg.Validate()
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
		return
	}
	if !s.requires(w, r.PathValue("id"), protocol.FeatureBrowser) {
		return
	}
	reply, ok := s.commandWithin(protocol.BrowserTimeout+browserSlack, w, r, func(requestID string) protocol.ControlMessage {
		msg.RequestID = requestID
		return msg
	})
	if ok {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply.Data)
	}
}
