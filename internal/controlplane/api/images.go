package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/images"
)

// ImageRoutes expõe a segurança das imagens. Aceitar uma falha e trocar a chave são
// decisões de gente: nenhum token as alcança.
type ImageRoutes struct {
	Images *images.Service
}

// Register adiciona as rotas.
func (i *ImageRoutes) Register(mux *http.ServeMux, s *Server) {
	s.routes(mux,
		route{
			pattern: "GET /api/v1/image-exceptions", summary: "Lista as exceções de segurança das imagens", handler: i.handleExceptions, scopes: []cp.Scope{cp.BlueprintsRead}, list: &exceptionList, out: cp.ImageException{},
			note: "Inclui as vencidas e as revogadas. Quem não administra vê as da organização, as dos agentes e as dos blueprints que usa.",
		},
		route{
			pattern: "POST /api/v1/image-exceptions", summary: "Aceita uma falha por um prazo", handler: i.handleCreateException, action: cp.ManageImageExceptions,
			body: images.ExceptionRequest{}, needs: []string{"scope", "kind", "reason", "days"}, status: http.StatusCreated, out: cp.ImageException{},
		},
		route{pattern: "DELETE /api/v1/image-exceptions/{id}", summary: "Encerra uma exceção antes do prazo", handler: i.handleRevokeException, action: cp.ManageImageExceptions},
		route{pattern: "GET /api/v1/image-security", summary: "Mostra a situação da verificação e da assinatura das imagens", handler: i.handleSecurity, action: cp.ManageOrganization, out: images.Security{}},
		route{
			pattern: "POST /api/v1/image-security/signing-key/rotate", summary: "Troca a chave que assina as imagens", handler: i.handleRotate, action: cp.RotateSigningKey,
			body: rotateBody{}, out: images.Rotation{},
			note: "Com `leaked`, a chave anterior deixa de valer na hora, e cada imagem precisa ser construída de novo.",
		},
	)
}

func (i *ImageRoutes) handleExceptions(w http.ResponseWriter, r *http.Request) {
	list, err := i.Images.Exceptions(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, exceptionList, list)
}

func (i *ImageRoutes) handleCreateException(w http.ResponseWriter, r *http.Request) {
	var req images.ExceptionRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	e, err := i.Images.CreateException(r.Context(), UserFrom(r), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

func (i *ImageRoutes) handleRevokeException(w http.ResponseWriter, r *http.Request) {
	if err := i.Images.RevokeException(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (i *ImageRoutes) handleSecurity(w http.ResponseWriter, r *http.Request) {
	status, err := i.Images.Security(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

type rotateBody struct {
	Leaked bool `json:"leaked"`
}

func (i *ImageRoutes) handleRotate(w http.ResponseWriter, r *http.Request) {
	var body rotateBody
	if !DecodeJSON(w, r, &body) {
		return
	}
	out, err := i.Images.Rotate(r.Context(), UserFrom(r), body.Leaked)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
