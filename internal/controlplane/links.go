package controlplane

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Tipos de vínculo. São de qualquer ferramenta: Source diz de qual.
const (
	LinkIssue    = "issue"
	LinkChange   = "change" // MR, PR ou equivalente
	LinkAlert    = "alert"
	LinkSchedule = "schedule"
	LinkDocument = "document"
	LinkOther    = "link"
)

// Estados de um LinkChange; vazio quando não se sabe.
const (
	LinkOpen   = "open"
	LinkMerged = "merged"
	LinkClosed = "closed"
)

const (
	maxLinks     = 50
	maxLinkTitle = 200
	maxActivity  = 50
)

// Link é algo de fora ligado ao trabalho de uma sandbox.
type Link struct {
	Kind string `json:"kind"`
	// Source é de onde veio: gitlab, github, grafana ou o nome de outra ferramenta.
	Source string `json:"source"`
	Ref    string `json:"ref"` // como a ferramenta chama: #12, !3, PROJ-45
	Title  string `json:"title"`
	// TitleHidden diz que há um título, e que só o dono o lê.
	TitleHidden bool   `json:"titleHidden,omitempty"`
	URL         string `json:"url"`
	State       string `json:"state"`
	// Session é a sessão que nasceu do vínculo; vazio vale para a sandbox.
	Session string `json:"session"`
	// Origin marca o que abriu a sandbox.
	Origin    bool      `json:"origin"`
	CreatedAt time.Time `json:"createdAt"`
}

// Work é a que a sandbox está ligada e o que já aconteceu nela.
type Work struct {
	Links    []Link       `json:"links"`
	Activity []AuditEntry `json:"activity"` // mais recentes primeiro
}

// Work reúne os vínculos e a atividade de uma sandbox.
func (s *Service) Work(ctx context.Context, user User, sandboxID string) (Work, error) {
	sb, err := s.Get(ctx, user, ReadActivity, sandboxID)
	if err != nil {
		return Work{}, err
	}
	tasks, err := s.store.ListTasks(ctx, sb.OwnerID)
	if err != nil {
		return Work{}, err
	}
	out := Work{Links: []Link{}}
	targets := []string{sb.ID}
	for _, t := range tasks {
		if t.SandboxID != sb.ID {
			continue
		}
		targets = append(targets, t.ID)
		trigger, err := s.store.GetTrigger(ctx, t.TriggerID)
		if err != nil {
			return Work{}, err
		}
		if trigger.IsSchedule() {
			targets = append(targets, trigger.ID) // cada execução é registrada no agendamento
		}
		out.Links = append(out.Links, originLink(trigger, t))
	}
	links, err := s.store.ListLinks(ctx, sb.ID)
	if err != nil {
		return Work{}, err
	}
	out.Links = append(out.Links, links...)
	if user.ID != sb.OwnerID {
		hideTitles(out.Links)
	}
	activity, err := s.store.TargetAudit(ctx, targets, maxActivity)
	out.Activity = redact(activity, user, sb.OwnerID)
	return out, err
}

// hideTitles tira o título dos vínculos: quem o escreve é o agente ou o evento,
// e o que se passa na sessão é só do dono. O endereço e a referência ficam.
func hideTitles(links []Link) {
	for i := range links {
		links[i].TitleHidden, links[i].Title = links[i].Title != "", ""
	}
}

// originLink descreve o que abriu a tarefa.
func originLink(trigger Trigger, t Task) Link {
	l := Link{Kind: LinkAlert, Source: trigger.Provider, Title: t.Title, URL: t.IssueURL, Session: t.Session, Origin: true, CreatedAt: t.CreatedAt}
	switch {
	case t.IssueIID > 0:
		l.Kind, l.Ref = LinkIssue, fmt.Sprintf("%s#%d", t.Project, t.IssueIID)
	case trigger.IsSchedule():
		l.Kind = LinkSchedule
	}
	return l
}

// AddLink liga algo à sandbox. Repetir o endereço atualiza o que já existe.
func (s *Service) AddLink(ctx context.Context, sandboxID string, l Link) error {
	if !slices.Contains([]string{LinkIssue, LinkChange, LinkDocument, LinkOther}, l.Kind) {
		return fmt.Errorf("%w: tipo de vínculo desconhecido", ErrInvalidInput)
	}
	u, err := url.Parse(l.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || len(l.URL) > 2000 {
		return fmt.Errorf("%w: informe um endereço http(s), sem usuário nem senha", ErrInvalidInput)
	}
	for _, f := range []struct {
		name  string
		value *string
		max   int
	}{{"a origem", &l.Source, 40}, {"a referência", &l.Ref, 80}, {"o título", &l.Title, maxLinkTitle}} {
		*f.value = strings.Join(strings.Fields(*f.value), " ")
		if utf8.RuneCountInString(*f.value) > f.max || strings.ContainsFunc(*f.value, HiddenRune) {
			return fmt.Errorf("%w: %s aceita até %d caracteres", ErrInvalidInput, f.name, f.max)
		}
	}
	links, err := s.store.ListLinks(ctx, sandboxID)
	if err != nil {
		return err
	}
	known := slices.ContainsFunc(links, func(o Link) bool { return o.URL == l.URL })
	if !known && len(links) >= maxLinks {
		return fmt.Errorf("%w: limite de %d vínculos por sandbox", ErrConflict, maxLinks)
	}
	return s.store.PutLink(ctx, sandboxID, l)
}
