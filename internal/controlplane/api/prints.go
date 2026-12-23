package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
)

// printRoutes expõem os prints do navegador da sandbox. Nenhuma aceita token de API: a
// regra é a dos anexos, só o dono, pela interface.
func (s *Server) printRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{
			pattern: "GET /api/v1/sandboxes/{id}/prints", summary: "Lista os prints que o agente tirou no navegador", handler: s.handlePrints,
			note: "Só o dono os vê. Somem no prazo de `printKeep`, ou com a sandbox.", list: &printList, out: cp.Print{},
		},
		route{
			pattern: "GET /api/v1/sandboxes/{id}/prints/{print}", summary: "Mostra um print", handler: s.handlePrint, media: "image/png, image/jpeg",
		},
		route{
			pattern: "GET /api/v1/sandboxes/{id}/prints/{print}/thumbnail", summary: "Mostra a miniatura de um print", handler: s.handlePrintThumb, media: "image/jpeg, image/png",
			note: "Tem o mesmo dono e o mesmo prazo do print.",
		},
		route{
			pattern: "GET /api/v1/sandboxes/{id}/print-targets", summary: "Diz em que MRs ou PRs um print pode sair e quem o veria", handler: s.handlePrintTargets, out: cp.PrintTargets{},
			note: "`unavailable` traz o motivo quando o servidor de código não aceita imagens pela API.",
		},
		route{
			pattern: "POST /api/v1/sandboxes/{id}/prints/{print}/publish", summary: "Publica um print num MR ou PR da sandbox", handler: s.handlePublishPrint,
			body: cp.PublishPrintRequest{}, needs: []string{"number", "audience"}, status: http.StatusCreated, out: cp.PrintPost{},
			note: "`audience` repete quem pode ver a imagem, como `print-targets` disse: se mudou, nada sai (`409`). Apagar o print depois não o tira do servidor de código.",
		},
		route{pattern: "DELETE /api/v1/sandboxes/{id}/prints/{print}", summary: "Apaga um print", handler: s.handleDeletePrint},
	)
}

func (s *Server) handlePrints(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.Prints(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, printList, list)
}

// handlePrint devolve a imagem. O tipo foi conferido ao guardá-la, e, aberta sozinha, ela
// não roda nada.
func (s *Server) handlePrint(w http.ResponseWriter, r *http.Request) {
	print, image, err := s.svc.PrintImage(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("print"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writePrint(w, print.MediaType, image)
}

func (s *Server) handlePrintThumb(w http.ResponseWriter, r *http.Request) {
	image, mediaType, err := s.svc.PrintThumb(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("print"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writePrint(w, mediaType, image)
}

func writePrint(w http.ResponseWriter, mediaType string, image []byte) {
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write(image)
}

func (s *Server) handlePrintTargets(w http.ResponseWriter, r *http.Request) {
	targets, err := s.svc.PrintTargets(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, targets)
}

func (s *Server) handlePublishPrint(w http.ResponseWriter, r *http.Request) {
	var req cp.PublishPrintRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	post, err := s.svc.PublishPrint(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("print"), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, post)
}

func (s *Server) handleDeletePrint(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.DeletePrint(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("print")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
