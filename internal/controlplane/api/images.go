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
		route{
			pattern: "GET /api/v1/image-cleanup", summary: "Mostra a limpeza das imagens sem uso", handler: i.handleCleanup, action: cp.ManageOrganization, out: images.Cleanup{},
			note: "Traz o modo, a última lista, com o tamanho e desde quando cada imagem está sem uso, e a recuperação do disco do registry.",
		},
		route{
			pattern: "PUT /api/v1/image-cleanup", summary: "Escolhe o que a limpeza das imagens faz", handler: i.handleConfigureCleanup, action: cp.ManageOrganization,
			body: images.CleanupSettings{}, needs: []string{"mode"}, out: images.Cleanup{},
			note: "`mode` é `off`, `report` (só relata) ou `delete` (apaga depois de 7 dias sem uso), que só é aceito depois de um relatório.",
		},
		route{
			pattern: "DELETE /api/v1/image-cleanup/leftovers", summary: "Apaga agora uma imagem sem uso", handler: i.handleDeleteLeftover, action: cp.CleanImages,
			query: []param{{name: "ref", about: "A imagem, como na lista", required: true}},
			note:  "O uso é conferido de novo: responde 409 se algo voltou a usá-la.",
		},
		route{
			pattern: "POST /api/v1/image-cleanup/compact", summary: "Recupera o disco do registry do cluster", handler: i.handleCompact, action: cp.CleanImages, status: http.StatusAccepted,
			note: "O registry para por alguns minutos, assim que nenhuma imagem estiver sendo construída ou verificada.",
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

// handleCleanup devolve a situação da limpeza, também depois de mudá-la.
func (i *ImageRoutes) handleCleanup(w http.ResponseWriter, r *http.Request) {
	out, err := i.Images.Cleanup(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (i *ImageRoutes) handleConfigureCleanup(w http.ResponseWriter, r *http.Request) {
	var body images.CleanupSettings
	if !DecodeJSON(w, r, &body) {
		return
	}
	if err := i.Images.Configure(r.Context(), UserFrom(r), body); err != nil {
		writeDomainError(w, err)
		return
	}
	i.handleCleanup(w, r)
}

func (i *ImageRoutes) handleDeleteLeftover(w http.ResponseWriter, r *http.Request) {
	if err := i.Images.DeleteNow(r.Context(), UserFrom(r), r.URL.Query().Get("ref")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (i *ImageRoutes) handleCompact(w http.ResponseWriter, r *http.Request) {
	if err := i.Images.RequestCompact(r.Context(), UserFrom(r)); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
