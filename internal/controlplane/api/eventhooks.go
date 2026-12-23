package api

import (
	"net/http"

	"github.com/google/jsonschema-go/jsonschema"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/webhooks"
)

// eventHookRoutes expõe os webhooks de saída. Nenhuma aceita um token de API:
// quem tem um não abre um canal que continua valendo depois de o token ser
// revogado. Os webhooks que a plataforma recebe ficam em webhooks.go.
func (s *Server) eventHookRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{pattern: "GET /api/v1/webhooks", summary: "Lista os webhooks de saída", handler: s.handleListWebhooks, list: &webhookList, out: webhooks.View{}},
		route{
			pattern: "POST /api/v1/webhooks", summary: "Cria um webhook de saída", handler: s.handleCreateWebhook,
			note: "O segredo que assina as entregas vem só nesta resposta, em `secret`.",
			body: webhooks.CreateRequest{}, needs: []string{"name", "url", "scope", "events"}, status: http.StatusCreated, out: webhooks.Created{},
		},
		route{
			pattern: "PATCH /api/v1/webhooks/{id}", summary: "Muda, pausa ou liga um webhook de saída", handler: s.handleUpdateWebhook,
			body: webhooks.UpdateRequest{}, out: webhooks.View{},
		},
		route{pattern: "DELETE /api/v1/webhooks/{id}", summary: "Apaga um webhook de saída e o histórico dele", handler: s.handleDeleteWebhook},
		route{
			pattern: "POST /api/v1/webhooks/{id}/secret", summary: "Troca o segredo de um webhook de saída", handler: s.handleRotateWebhookSecret,
			note: "O segredo antigo também assina por mais 24 horas.", out: webhookSecret{},
		},
		route{
			pattern: "POST /api/v1/webhooks/{id}/ping", summary: "Pede uma entrega de teste", handler: s.handlePingWebhook,
			status: http.StatusAccepted, out: cp.Delivery{},
		},
		route{
			pattern: "GET /api/v1/webhooks/{id}/deliveries", summary: "Lista as entregas dos últimos dias", handler: s.handleListDeliveries,
			list: &deliveryList, out: cp.Delivery{},
		},
		route{
			pattern: "POST /api/v1/webhooks/{id}/deliveries/{deliveryId}/resend", summary: "Envia de novo uma entrega que terminou", handler: s.handleResendDelivery,
			note: "O evento vai com o mesmo `id` e o mesmo corpo.", status: http.StatusAccepted, out: cp.Delivery{},
		},
		route{pattern: "GET /api/v1/webhook-policy", summary: "Mostra as regras dos webhooks de saída", handler: s.handleWebhookPolicy, out: cp.WebhookPolicy{}},
		route{
			pattern: "PUT /api/v1/webhook-policy", summary: "Muda as regras dos webhooks de saída", handler: s.handleSetWebhookPolicy, action: cp.ManageWebhooks,
			note: "Desligar para as entregas na hora e descarta as que esperavam.",
			body: cp.WebhookPolicy{}, needs: []string{"enabled", "hosts"}, out: cp.WebhookPolicy{},
		},
	)
}

type webhookSecret struct {
	Secret string `json:"secret"`
}

func (s *Server) handleListWebhooks(w http.ResponseWriter, r *http.Request) {
	list, err := s.webhooks.List(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, webhookList, list)
}

func (s *Server) handleCreateWebhook(w http.ResponseWriter, r *http.Request) {
	var req webhooks.CreateRequest
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusCreated)(s.webhooks.Create(r.Context(), UserFrom(r), req))
	}
}

func (s *Server) handleUpdateWebhook(w http.ResponseWriter, r *http.Request) {
	var req webhooks.UpdateRequest
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusOK)(s.webhooks.Update(r.Context(), UserFrom(r), r.PathValue("id"), req))
	}
}

func (s *Server) handleDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	if err := s.webhooks.Delete(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRotateWebhookSecret(w http.ResponseWriter, r *http.Request) {
	secret, err := s.webhooks.RotateSecret(r.Context(), UserFrom(r), r.PathValue("id"))
	respond(w, http.StatusOK)(webhookSecret{secret}, err)
}

func (s *Server) handlePingWebhook(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusAccepted)(s.webhooks.Ping(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleListDeliveries(w http.ResponseWriter, r *http.Request) {
	writePage(w, r, deliveryList, func(q cp.PageQuery) ([]cp.Delivery, error) {
		return s.webhooks.Deliveries(r.Context(), UserFrom(r), r.PathValue("id"), q)
	}, func(d cp.Delivery) cp.Position { return cp.Position{At: d.CreatedAt, ID: d.ID} })
}

func (s *Server) handleResendDelivery(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusAccepted)(s.webhooks.Resend(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("deliveryId")))
}

func (s *Server) handleWebhookPolicy(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.webhooks.Policy(r.Context()))
}

func (s *Server) handleSetWebhookPolicy(w http.ResponseWriter, r *http.Request) {
	var req cp.WebhookPolicy
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusOK)(s.webhooks.SetPolicy(r.Context(), UserFrom(r), req))
	}
}

// eventSummaries diz o que cada evento conta, para a especificação.
var eventSummaries = map[cp.EventType]string{
	cp.EventTaskStarted:           "Uma tarefa autônoma começou",
	cp.EventTaskWaiting:           "Uma tarefa autônoma espera a pessoa ou uma vaga",
	cp.EventTaskCompleted:         "Uma tarefa autônoma terminou",
	cp.EventTaskFailed:            "Uma tarefa autônoma falhou",
	cp.EventTaskCanceled:          "Uma tarefa autônoma saiu da fila sem começar",
	cp.EventSandboxCreated:        "Uma sandbox foi criada",
	cp.EventSandboxReady:          "Uma sandbox ficou pronta para uso",
	cp.EventSandboxSuspended:      "Uma sandbox foi suspensa",
	cp.EventSandboxExpiring:       "Uma sandbox tem data para ser apagada",
	cp.EventSandboxDeleted:        "Uma sandbox foi apagada",
	cp.EventSandboxFailed:         "Uma sandbox falhou",
	cp.EventSessionWaiting:        "Uma sessão espera a pessoa",
	cp.EventChangeOpened:          "A plataforma abriu um merge request ou pull request",
	cp.EventBlueprintUpdated:      "Uma versão testada de um blueprint passou a valer",
	cp.EventBlueprintUpdateFailed: "Uma versão de um blueprint não passou na construção, na verificação ou no teste",
	cp.EventAuditRecorded:         "Um registro entrou na auditoria",
	cp.EventPing:                  "Teste pedido na tela",
}

// eventDocs descreve o que os webhooks de saída enviam, na seção `webhooks` da
// especificação.
func eventDocs(schemas *schemas) (map[string]object, error) {
	header := func(name, about string) object {
		return object{"name": name, "in": "header", "required": true, "description": about, "schema": object{"type": "string"}}
	}
	out := map[string]object{}
	for typ, data := range cp.EventBodies() {
		patience := "24"
		if typ == cp.EventAuditRecorded {
			patience = "72"
		}
		schema, err := eventSchema(schemas, typ, data)
		if err != nil {
			return nil, err
		}
		out[string(typ)] = object{"post": object{
			"operationId": operationID(route{pattern: "ON /api/v1/" + string(typ)}), "summary": eventSummaries[typ], "tags": []string{"events"},
			"description": "Qualquer resposta 2xx confirma a entrega; 410 desliga o webhook. As outras são tentadas de novo por até " + patience + " horas, com o mesmo `id`.",
			"parameters": []object{
				header("webhook-id", "O `id` do evento: o mesmo a cada tentativa"),
				header("webhook-timestamp", "Horário da tentativa, em segundos desde 1970"),
				header("webhook-signature", "`v1,` e o HMAC-SHA256 em base64 de `id.horário.corpo`. Durante a troca do segredo, duas assinaturas separadas por espaço"),
			},
			"requestBody": object{"required": true, "content": content(jsonMedia, schema)},
			"responses":   object{"2XX": object{"description": "Recebido"}},
		}}
	}
	return out, nil
}

// eventSchema é o esquema do evento, com o corpo daquele tipo.
func eventSchema(schemas *schemas, typ cp.EventType, data any) (*jsonschema.Schema, error) {
	envelope, err := schemas.of(cp.WebhookEvent{}, false)
	if err != nil {
		return nil, err
	}
	body, err := schemas.of(data, false)
	if err != nil {
		return nil, err
	}
	return &jsonschema.Schema{AllOf: []*jsonschema.Schema{envelope, {Properties: map[string]*jsonschema.Schema{"type": enum(typ), "data": body}}}}, nil
}
