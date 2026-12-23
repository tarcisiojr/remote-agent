package controlplane

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// AuditEventData é o corpo de audit.recorded, e o que cada linha do arquivo
// exportado traz.
type AuditEventData struct {
	Entry AuditRecord `json:"entry"`
}

// AuditRecord é um registro da auditoria como ele sai da plataforma.
type AuditRecord struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	// Actor é quem fez; sem id, foi a própria plataforma.
	Actor AuditActor `json:"actor"`
	// Token é o token de API usado; ausente, foi pelo navegador ou por um agente.
	Token  *AuditToken `json:"token,omitempty"`
	Target string      `json:"target"`
	Detail string      `json:"detail,omitempty"`
	// DetailHidden diz que há um detalhe, e que ele não sai da plataforma.
	DetailHidden bool `json:"detailHidden,omitempty"`
}

// AuditActor é quem fez a ação.
type AuditActor struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
}

// AuditToken é o token de API com que a ação foi feita.
type AuditToken struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// insideDetails são as ações de openDetails cujo detalhe é só o nome da sessão:
// quem o escreve é a pessoa ou o evento de fora, e ele não vai para fora da
// plataforma, como nos outros eventos da organização.
var insideDetails = []string{"session.create", "session.create_by_agent", "session.kill"}

// sessionInDetail é o nome da sessão no meio de um detalhe que sai.
var sessionInDetail = regexp.MustCompile(`sessão=\S+`)

// Outside é o registro para quem está fora da plataforma. O detalhe fechado não
// sai nem no arquivo de quem fez a ação: o arquivo passa por outras mãos.
func (e AuditEntry) Outside() AuditRecord {
	out := AuditRecord{ID: e.ID, Action: e.Action, Actor: AuditActor{ID: e.ActorID, Name: e.Actor}, Target: e.Target}
	if e.TokenID != "" {
		out.Token = &AuditToken{ID: e.TokenID, Name: e.TokenName}
	}
	if openDetail(e.Action) && !slices.Contains(insideDetails, e.Action) {
		out.Detail = sessionInDetail.ReplaceAllString(e.Detail, "sessão=oculta")
	} else {
		out.DetailHidden = e.Detail != ""
	}
	return out
}

// AuditFact é o registro que acabou de ser gravado. O id do evento vem do id
// dele: a entrega e o arquivo dizem o mesmo, e quem recebe reconhece a repetição.
func AuditFact(e AuditEntry) Fact {
	return Fact{Type: EventAuditRecorded, OwnerID: e.ActorID, Audit: &e, Key: e.ID, At: e.At}
}

// AuditFormat é o formato do arquivo da auditoria.
type AuditFormat string

// Formatos do arquivo.
const (
	AuditJSONL AuditFormat = "jsonl"
	AuditCSV   AuditFormat = "csv"
)

// ExportedAudit é uma linha do arquivo: o mesmo evento que um webhook recebe.
type ExportedAudit struct {
	WebhookEvent
	Entry AuditRecord
	// Raw é o JSON do evento, igual ao corpo da entrega.
	Raw []byte
}

const auditExportPage = 1000

// ExportAudit entrega a emit a auditoria que passa pelos filtros, do registro mais
// antigo para o mais novo, em trechos: o arquivo inteiro nunca está na memória. A
// exportação entra na auditoria antes do primeiro trecho, e sem isso nada sai.
func (s *Service) ExportAudit(ctx context.Context, user User, format AuditFormat, filters []Filter, emit func([]ExportedAudit) error) error {
	if err := Authorize(user, ExportAudit, OrgWide); err != nil {
		return err
	}
	if format != AuditJSONL && format != AuditCSV {
		return fmt.Errorf("%w: o formato é jsonl ou csv", ErrInvalidInput)
	}
	// Sem o limite, uma auditoria movimentada faria o arquivo nunca acabar.
	q := PageQuery{
		Asc: true, Limit: auditExportPage,
		Filters: append(slices.Clone(filters), Filter{Field: "at", Op: OpLte, Values: []any{s.now().UTC()}}),
	}
	list, err := s.store.PageAudit(ctx, q)
	if err != nil {
		return err
	}
	if err := s.store.AppendAudit(ctx, NewAudit(user, "audit.export", "", "formato="+string(format)+describeFilters(filters))); err != nil {
		return fmt.Errorf("registrando a exportação: %w", err)
	}
	for {
		page := make([]ExportedAudit, len(list))
		for i, e := range list {
			body := AuditFact(e).Body("", EventPerson{}, nil)
			page[i] = ExportedAudit{
				WebhookEvent: WebhookEvent{ID: body.ID, Type: EventAuditRecorded, Version: EventVersion, Timestamp: body.At},
				Entry:        e.Outside(), Raw: body.Hidden,
			}
		}
		if err := emit(page); err != nil || len(list) < q.Limit {
			return err
		}
		last := list[len(list)-1]
		q.After = &Position{At: last.At, ID: last.ID}
		if list, err = s.store.PageAudit(ctx, q); err != nil {
			return err
		}
	}
}

// describeFilters resume os filtros na auditoria.
func describeFilters(filters []Filter) string {
	var out strings.Builder
	for _, f := range filters {
		values := make([]string, len(f.Values))
		for i, v := range f.Values {
			if at, ok := v.(time.Time); ok {
				values[i] = at.UTC().Format(time.RFC3339)
			} else {
				raw, _ := json.Marshal(v) // texto entre aspas: ele não imita outro filtro
				values[i] = string(raw)
			}
		}
		op := map[FilterOp]string{OpEq: "=", OpGt: ">", OpGte: ">=", OpLt: "<", OpLte: "<=", OpLike: "~"}[f.Op]
		out.WriteString(" " + f.Field + cmp.Or(op, "=") + strings.Join(values, ","))
	}
	return out.String()
}
