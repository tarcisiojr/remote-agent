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
	w.Header().Set("Content-Type", print.MediaType)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write(image)
}

func (s *Server) handleDeletePrint(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.DeletePrint(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("print")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
