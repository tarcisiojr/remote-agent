package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/profiles"
	"remote-agents/internal/protocol"
)

// maxSkillBody limita o corpo com uma skill: o maior perfil que a organização
// aceita, com folga para os escapes do JSON.
const maxSkillBody = 8 << 20

func (s *Server) profileRoutes(mux *http.ServeMux) {
	read, write := []cp.Scope{cp.ProfileRead}, []cp.Scope{cp.ProfileWrite}
	const level = "`level` é `me` (o seu perfil), `organization` ou o id de um time. Um token de API só alcança `me`."
	const mine = "Um token de API só alcança o que é do seu próprio perfil."
	s.routes(mux,
		route{pattern: "GET /api/v1/profiles/{level}", summary: "Mostra as instruções e as skills de um perfil", note: level, handler: s.handleGetProfile, scopes: read, out: profileView{}},
		route{
			pattern: "PUT /api/v1/profiles/{level}/instructions", summary: "Grava as instruções de um perfil; vazias, apaga", note: level,
			handler: s.handleSaveInstructions, scopes: write, body: instructionsRequest{}, needs: []string{"text", "version"},
		},
		route{
			pattern: "POST /api/v1/profiles/{level}/skills", summary: "Cria uma skill", note: level, handler: s.handleCreateSkill, scopes: write,
			body: skillFiles{}, needs: []string{"files"}, status: http.StatusCreated, out: profileItemView{},
		},
		route{
			pattern: "POST /api/v1/profiles/{level}/imports", summary: "Lê uma skill de um .zip ou .tar.gz, sem gravar", note: level,
			handler: s.handleImportSkill, scopes: write, bodyMedia: "application/octet-stream", out: skillFiles{},
		},
		route{
			pattern: "GET /api/v1/profile-items/{id}", summary: "Mostra as instruções ou uma skill, com o conteúdo", note: mine, handler: s.handleGetProfileItem, scopes: read,
			query: []param{{name: "version", about: "Uma versão guardada; sem isto, a em vigor"}}, out: profileItemView{},
		},
		route{
			pattern: "PUT /api/v1/profile-items/{id}", summary: "Grava uma versão nova da skill", note: mine, handler: s.handleUpdateSkill, scopes: write,
			body: profiles.SkillRequest{}, needs: []string{"files", "version"}, out: profileItemView{},
		},
		route{
			pattern: "PUT /api/v1/profile-items/{id}/state", summary: "Liga, desliga ou torna obrigatória uma skill", note: mine, handler: s.handleSkillState, scopes: write,
			body: skillState{}, needs: []string{"enabled", "required"}, out: profileItemView{},
		},
		route{pattern: "DELETE /api/v1/profile-items/{id}", summary: "Apaga as instruções ou uma skill, com as versões", note: mine, handler: s.handleDeleteProfileItem, scopes: write},
		route{pattern: "GET /api/v1/profile-items/{id}/versions", summary: "Lista as versões guardadas", note: mine, handler: s.handleProfileVersions, scopes: read, out: profileVersions{}},
		route{
			pattern: "POST /api/v1/profile-items/{id}/restore", summary: "Volta a uma versão guardada, que vira a mais nova", note: mine, handler: s.handleRestoreProfile, scopes: write,
			body: restoreRequest{}, needs: []string{"version"}, out: profileItemView{},
		},
		route{pattern: "PUT /api/v1/profile-items/{id}/dismissed", summary: "Dispensa, só para você, uma skill do time ou da organização", handler: s.handleDismissSkill, body: dismissRequest{}, needs: []string{"dismissed"}},
		route{
			pattern: "GET /api/v1/profile-preview", summary: "Mostra o que o agente de uma sandbox nova receberia", handler: s.handleProfilePreview,
			query: []param{{name: "teamId", about: "Time da sandbox; vazio, pessoal"}, {name: "blueprint", about: "Id do blueprint; vazio, o padrão"}}, out: profiles.Preview{},
		},
		route{pattern: "GET /api/v1/profile-policy", summary: "Mostra as regras da organização para os perfis", handler: s.handleProfilePolicy, out: cp.ProfilePolicy{}},
		route{
			pattern: "PUT /api/v1/profile-policy", summary: "Troca as regras da organização para os perfis", handler: s.handleSetProfilePolicy, action: cp.ManageOrganization,
			body: cp.ProfilePolicy{}, needs: []string{"personalSkills", "commands", "maxFileKb", "maxFiles", "maxSkills", "maxLevelKb", "personalPlaybooks", "maxPlaybooks", "personalMcp", "maxMcpServers", "maxMcpKb", "mcpSeconds", "mcpLogins"},
		},
		route{pattern: "GET /api/v1/teams/{id}/profile-policy", summary: "Mostra o que o time restringe nos perfis", handler: s.handleTeamProfilePolicy, out: cp.TeamProfilePolicy{}},
		route{
			pattern: "PUT /api/v1/teams/{id}/profile-policy", summary: "Restringe os perfis nas sandboxes do time", handler: s.handleSetTeamProfilePolicy,
			body: cp.TeamProfilePolicy{}, needs: []string{"personalSkills", "commands", "personalPlaybooks", "personalMcp", "mcpLogins"},
		},
		route{pattern: "GET /api/v1/sandboxes/{id}/profile", summary: "Mostra o perfil em vigor na sandbox e se há um novo", handler: s.handleSandboxProfile, out: profiles.SandboxView{}},
		route{pattern: "POST /api/v1/sandboxes/{id}/profile", summary: "Aplica o perfil de agora na sandbox ligada", handler: s.handleApplyProfile, status: http.StatusOK, out: profiles.SandboxView{}},
	)
}

// playbookRoutes expõe os playbooks. Os do time e da organização seguem o perfil deles.
func (s *Server) playbookRoutes(mux *http.ServeMux) {
	read, write := []cp.Scope{cp.ProfileRead}, []cp.Scope{cp.ProfileWrite}
	const mine = "Um token de API só alcança os do seu próprio perfil."
	s.routes(mux,
		route{pattern: "GET /api/v1/playbooks", summary: "Lista os playbooks que você pode usar", note: mine, handler: s.handlePlaybooks, scopes: read, out: playbookList{}},
		route{pattern: "GET /api/v1/playbook-examples", summary: "Mostra os playbooks prontos, que só existem depois de salvos", handler: s.handlePlaybookExamples, scopes: read, out: playbookExamples{}},
		route{
			pattern: "POST /api/v1/profiles/{level}/playbooks", summary: "Cria um playbook", note: "`level` é `me`, `organization` ou o id de um time. " + mine,
			handler: s.handleCreatePlaybook, scopes: write, body: cp.Playbook{}, needs: []string{"name", "text"}, status: http.StatusCreated, out: profileItemView{},
		},
		route{
			pattern: "PUT /api/v1/profile-items/{id}/playbook", summary: "Grava uma versão nova do playbook", note: "Gatilhos e agendamentos continuam na versão deles. " + mine,
			handler: s.handleUpdatePlaybook, scopes: write, body: profiles.PlaybookRequest{}, needs: []string{"playbook", "version"}, out: profileItemView{},
		},
		route{
			pattern: "POST /api/v1/profile-items/{id}/render", summary: "Preenche o playbook e devolve o pedido pronto, sem enviar", note: mine,
			handler: s.handleRenderPlaybook, scopes: read, body: profiles.RenderRequest{}, status: http.StatusOK, out: renderedPlaybook{},
		},
		route{pattern: "GET /api/v1/profile-items/{id}/uses", summary: "Mostra os gatilhos e agendamentos que usam o playbook", note: mine, handler: s.handlePlaybookUses, scopes: read, out: profiles.PlaybookUses{}},
	)
}

type playbookList struct {
	Playbooks []profiles.UsablePlaybook `json:"playbooks"`
}

type playbookExamples struct {
	Playbooks []cp.Playbook `json:"playbooks"`
}

type renderedPlaybook struct {
	Text string `json:"text"`
}

func (s *Server) handlePlaybooks(w http.ResponseWriter, r *http.Request) {
	list, err := s.profiles.Playbooks(r.Context(), UserFrom(r))
	respond(w, http.StatusOK)(playbookList{list}, err)
}

func (s *Server) handlePlaybookExamples(w http.ResponseWriter, _ *http.Request) {
	list, err := profiles.Examples()
	respond(w, http.StatusOK)(playbookExamples{list}, err)
}

func (s *Server) handleCreatePlaybook(w http.ResponseWriter, r *http.Request) {
	var p cp.Playbook
	if !DecodeJSON(w, r, &p) {
		return
	}
	i, err := s.profiles.CreatePlaybook(r.Context(), UserFrom(r), profileRef(r), p)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeCreated(w, http.StatusCreated, "/api/v1/profile-items/"+i.ID, s.itemView(r, i))
}

func (s *Server) handleUpdatePlaybook(w http.ResponseWriter, r *http.Request) {
	var req profiles.PlaybookRequest
	if DecodeJSON(w, r, &req) {
		i, err := s.profiles.UpdatePlaybook(r.Context(), UserFrom(r), r.PathValue("id"), req)
		respond(w, http.StatusOK)(s.itemView(r, i), err)
	}
}

func (s *Server) handleRenderPlaybook(w http.ResponseWriter, r *http.Request) {
	var req profiles.RenderRequest
	if DecodeJSON(w, r, &req) {
		text, err := s.profiles.Render(r.Context(), UserFrom(r), r.PathValue("id"), req)
		respond(w, http.StatusOK)(renderedPlaybook{text}, err)
	}
}

func (s *Server) handlePlaybookUses(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.profiles.PlaybookUses(r.Context(), UserFrom(r), r.PathValue("id")))
}

type instructionsRequest struct {
	Text string `json:"text"`
	// Version é a que se estava editando; zero se não havia nenhuma.
	Version int `json:"version"`
}

type skillFiles struct {
	Files map[string]string `json:"files"`
}

type skillState struct {
	Enabled  bool `json:"enabled"`
	Required bool `json:"required"`
}

type restoreRequest struct {
	Version int `json:"version"`
}

type dismissRequest struct {
	Dismissed bool `json:"dismissed"`
}

// profileItemView é o item com o nome de quem salvou a versão.
type profileItemView struct {
	cp.ProfileItem
	AuthorName string `json:"authorName"`
	// Playbook é o conteúdo, quando o item é um e ele foi pedido.
	Playbook *cp.Playbook `json:"playbook,omitempty"`
}

type profileVersionView struct {
	cp.ProfileVersion
	AuthorName string `json:"authorName"`
}

type profileVersions struct {
	Versions []profileVersionView `json:"versions"`
}

type profileView struct {
	profiles.Profile
	Instructions *profileItemView  `json:"instructions"`
	Skills       []profileItemView `json:"skills"`
	Playbooks    []profileItemView `json:"playbooks"`
}

func respondEmpty(w http.ResponseWriter, err error) {
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func profileRef(r *http.Request) cp.ProfileRef {
	return profiles.RefOf(UserFrom(r), r.PathValue("level"))
}

func (s *Server) itemView(r *http.Request, i cp.ProfileItem) profileItemView {
	v := profileItemView{ProfileItem: i, AuthorName: s.svc.OwnerNames(r.Context())(i.AuthorID)}
	if i.Kind == cp.ProfilePlaybook && i.Files != nil {
		if p, err := cp.PlaybookOf(i); err == nil {
			v.Playbook, v.Files = &p, nil
		}
	}
	return v
}

func (s *Server) handleGetProfile(w http.ResponseWriter, r *http.Request) {
	p, err := s.profiles.Get(r.Context(), UserFrom(r), profileRef(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	names := s.svc.OwnerNames(r.Context())
	out := profileView{Profile: p, Skills: make([]profileItemView, 0, len(p.Skills)), Playbooks: make([]profileItemView, 0, len(p.Playbooks))}
	if p.Instructions != nil {
		out.Instructions = &profileItemView{ProfileItem: *p.Instructions, AuthorName: names(p.Instructions.AuthorID)}
	}
	for _, i := range p.Skills {
		out.Skills = append(out.Skills, profileItemView{ProfileItem: i, AuthorName: names(i.AuthorID)})
	}
	for _, i := range p.Playbooks {
		out.Playbooks = append(out.Playbooks, profileItemView{ProfileItem: i, AuthorName: names(i.AuthorID)})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSaveInstructions(w http.ResponseWriter, r *http.Request) {
	var req instructionsRequest
	if decodeLimited(w, r, &req, maxSkillBody) {
		respondEmpty(w, s.profiles.SaveInstructions(r.Context(), UserFrom(r), profileRef(r), req.Text, req.Version))
	}
}

func (s *Server) handleCreateSkill(w http.ResponseWriter, r *http.Request) {
	var req skillFiles
	if !decodeLimited(w, r, &req, maxSkillBody) {
		return
	}
	i, err := s.profiles.CreateSkill(r.Context(), UserFrom(r), profileRef(r), profiles.SkillRequest{Files: req.Files})
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeCreated(w, http.StatusCreated, "/api/v1/profile-items/"+i.ID, s.itemView(r, i))
}

func (s *Server) handleImportSkill(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, profiles.MaxArchiveSize))
	if err != nil {
		writeErrorDetails(w, bodyError(err))
		return
	}
	files, err := s.profiles.Import(r.Context(), UserFrom(r), profileRef(r), data)
	respond(w, http.StatusOK)(skillFiles{files}, err)
}

func (s *Server) handleGetProfileItem(w http.ResponseWriter, r *http.Request) {
	version, err := strconv.Atoi(r.URL.Query().Get("version"))
	if r.URL.Query().Has("version") && (err != nil || version < 1) {
		writeErrorDetails(w, &apiError{http.StatusBadRequest, "invalid_request", "a versão é um número a partir de 1", []errorItem{{Field: "version", Location: "query", Message: "valor inválido"}}})
		return
	}
	i, err := s.profiles.Item(r.Context(), UserFrom(r), r.PathValue("id"), version)
	respond(w, http.StatusOK)(s.itemView(r, i), err)
}

func (s *Server) handleUpdateSkill(w http.ResponseWriter, r *http.Request) {
	var req profiles.SkillRequest
	if decodeLimited(w, r, &req, maxSkillBody) {
		i, err := s.profiles.UpdateSkill(r.Context(), UserFrom(r), r.PathValue("id"), req)
		respond(w, http.StatusOK)(s.itemView(r, i), err)
	}
}

func (s *Server) handleSkillState(w http.ResponseWriter, r *http.Request) {
	var req skillState
	if DecodeJSON(w, r, &req) {
		i, err := s.profiles.SetState(r.Context(), UserFrom(r), r.PathValue("id"), req.Enabled, req.Required)
		respond(w, http.StatusOK)(s.itemView(r, i), err)
	}
}

func (s *Server) handleDeleteProfileItem(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.profiles.Delete(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleProfileVersions(w http.ResponseWriter, r *http.Request) {
	list, err := s.profiles.Versions(r.Context(), UserFrom(r), r.PathValue("id"))
	names, out := s.svc.OwnerNames(r.Context()), profileVersions{Versions: make([]profileVersionView, 0, len(list))}
	for _, v := range list {
		out.Versions = append(out.Versions, profileVersionView{v, names(v.AuthorID)})
	}
	respond(w, http.StatusOK)(out, err)
}

func (s *Server) handleRestoreProfile(w http.ResponseWriter, r *http.Request) {
	var req restoreRequest
	if DecodeJSON(w, r, &req) {
		i, err := s.profiles.Restore(r.Context(), UserFrom(r), r.PathValue("id"), req.Version)
		respond(w, http.StatusOK)(s.itemView(r, i), err)
	}
}

func (s *Server) handleDismissSkill(w http.ResponseWriter, r *http.Request) {
	var req dismissRequest
	if DecodeJSON(w, r, &req) {
		respondEmpty(w, s.profiles.Dismiss(r.Context(), UserFrom(r), r.PathValue("id"), req.Dismissed))
	}
}

func (s *Server) handleProfilePreview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	respond(w, http.StatusOK)(s.profiles.Preview(r.Context(), UserFrom(r), q.Get("teamId"), q.Get("blueprint")))
}

func (s *Server) handleProfilePolicy(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.profiles.Policy(r.Context()))
}

func (s *Server) handleSetProfilePolicy(w http.ResponseWriter, r *http.Request) {
	var p cp.ProfilePolicy
	if DecodeJSON(w, r, &p) {
		respondEmpty(w, s.profiles.SetPolicy(r.Context(), UserFrom(r), p))
	}
}

func (s *Server) handleTeamProfilePolicy(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.profiles.TeamPolicy(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleSetTeamProfilePolicy(w http.ResponseWriter, r *http.Request) {
	var p cp.TeamProfilePolicy
	if DecodeJSON(w, r, &p) {
		respondEmpty(w, s.profiles.SetTeamPolicy(r.Context(), UserFrom(r), r.PathValue("id"), p))
	}
}

func (s *Server) handleSandboxProfile(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.profiles.SandboxStatus(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleApplyProfile(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.profiles.Apply(r.Context(), UserFrom(r), r.PathValue("id")))
}

// handleAgentProfile entrega à sandbox que o Relay autenticou o perfil dela.
func (s *Server) handleAgentProfile(w http.ResponseWriter, r *http.Request) {
	p, err := s.profiles.ForSandbox(r.Context(), r.Header.Get(protocol.SandboxHeader))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	// Escapar <, > e & faria cada um ocupar 6 bytes, e um perfil no teto passaria
	// de protocol.MaxProfileSize.
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(p)
}

// handleProfileApplied registra o que a sandbox disse ter aplicado.
func (s *Server) handleProfileApplied(w http.ResponseWriter, r *http.Request) {
	var result protocol.ProfileResult
	if DecodeJSON(w, r, &result) {
		respondEmpty(w, s.profiles.Applied(r.Context(), r.Header.Get(protocol.SandboxHeader), result))
	}
}
