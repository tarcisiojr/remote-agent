package api

import (
	"net/http"

	"remote-agents/internal/controlplane/recordings"
)

// recordingRoutes expõem as gravações das sessões. Nenhuma aceita token de API: gravar, ver e
// baixar é da pessoa, pela interface.
func (s *Server) recordingRoutes(mux *http.ServeMux) {
	const session = "/api/v1/sandboxes/{id}/sessions/{name}/recording"
	s.routes(mux,
		route{
			pattern: "GET " + session, summary: "Diz se a sessão está sendo gravada", handler: s.handleRecordingState, out: recordings.State{},
			note: "Só para quem é dono da sandbox. Traz também o que a política deixa e a última gravação da sessão, com o motivo de ter parado.",
		},
		route{
			pattern: "POST " + session, summary: "Começa a gravar a sessão", handler: s.handleStartRecording, status: http.StatusCreated, out: recordings.Recording{},
			note: "Grava só o que aparece na tela, nunca as teclas. Quem acompanha ou conduz a sessão é avisado antes de a gravação começar. Responde 403 se a organização ou o time não deixa (`recording.enabled`) e 409 se a sessão não está aberta, já está sendo gravada, não há espaço, a sandbox é de antes deste recurso ou a instalação não tem cofre.",
		},
		route{pattern: "DELETE " + session, summary: "Para de gravar a sessão", handler: s.handleStopRecording},
		route{
			pattern: "GET /api/v1/recordings", summary: "Lista as suas gravações", handler: s.handleRecordings, list: &recordingList, out: recordings.Recording{},
			note: "Só as da própria pessoa. Uma gravação dura mais que a sandbox e se apaga em `expiresAt`.",
		},
		route{
			pattern: "GET /api/v1/recordings/{id}/content", summary: "Mostra uma gravação", handler: s.handleRecordingContent, media: "application/x-asciicast",
			note: "No formato asciicast v2. Só para quem gravou; fica na auditoria.",
		},
		route{
			pattern: "GET /api/v1/recordings/{id}/download", summary: "Baixa uma gravação", handler: s.handleDownloadRecording, media: "application/x-asciicast",
			note: "O mesmo conteúdo, num arquivo `.cast`. O arquivo sai sem cifra.",
		},
		route{pattern: "DELETE /api/v1/recordings/{id}", summary: "Apaga uma gravação", handler: s.handleDeleteRecording},
		route{
			pattern: "GET /api/v1/organization/recordings", summary: "Lista quanto as gravações de cada pessoa ocupam", handler: s.handleStoredRecordings, list: &storedRecordingList, out: recordings.Stored{},
			note: "Para quem administra: de quem é, quando começou, quanto dura e ocupa. Não diz a sandbox nem a sessão, não traz o id e não abre o conteúdo. Quem administra só apaga encurtando `recording.keepDays`.",
		},
	)
}

func (s *Server) handleRecordingState(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.recordings.State(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("name")))
}

func (s *Server) handleStartRecording(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusCreated)(s.recordings.Start(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("name")))
}

func (s *Server) handleStopRecording(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.recordings.Stop(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("name")))
}

func (s *Server) handleRecordings(w http.ResponseWriter, r *http.Request) {
	list, err := s.recordings.Mine(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, recordingList, list)
}

func (s *Server) handleStoredRecordings(w http.ResponseWriter, r *http.Request) {
	list, err := s.recordings.Stored(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, storedRecordingList, list)
}

func (s *Server) handleDeleteRecording(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.recordings.Delete(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleRecordingContent(w http.ResponseWriter, r *http.Request) {
	s.writeRecording(w, r, false)
}

func (s *Server) handleDownloadRecording(w http.ResponseWriter, r *http.Request) {
	s.writeRecording(w, r, true)
}

// writeRecording responde o conteúdo. Aberto sozinho no navegador, ele não roda nada.
func (s *Server) writeRecording(w http.ResponseWriter, r *http.Request, download bool) {
	content, err := s.recordings.Read(r.Context(), UserFrom(r), r.PathValue("id"), download)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/x-asciicast")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	if download {
		h.Set("Content-Disposition", `attachment; filename="gravacao-`+content.StartedAt.UTC().Format("20060102-150405")+`.cast"`)
	}
	if err := content.Copy(r.Context(), w); err != nil {
		s.log.WarnContext(r.Context(), "a gravação não saiu inteira", "gravacao", content.ID, "erro", err)
		panic(http.ErrAbortHandler) // corta a conexão: o navegador não a toma por inteira
	}
}
