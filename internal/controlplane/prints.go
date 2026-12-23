package controlplane

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // os formatos que o navegador da sandbox produz
	_ "image/png"
	"net/url"
	"strings"
	"time"

	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

const (
	// maxPrints é quantos prints uma sandbox guarda: o mais antigo dá lugar ao novo.
	maxPrints = 30
	// maxPrintsPerMinute contém o agente em laço, que trocaria os prints úteis por iguais.
	maxPrintsPerMinute = 10
	maxPrintAddress    = 300
	maxPrintTitle      = 120
	// maxPrintSide recusa uma imagem que só pareceria pequena: ela é aberta na tela do dono.
	maxPrintSide = 4096
)

// Print é uma imagem da página, tirada pelo agente no navegador da sandbox. É dado do
// dono, como os anexos: quem administra não a vê.
type Print struct {
	ID        string `json:"id"`
	SandboxID string `json:"sandboxId"`
	// Session é a sessão que o tirou, como a sandbox a informou.
	Session string `json:"session,omitempty"`
	// URL vai sem a consulta, que pode levar um segredo. Ela e Title vêm da página.
	URL       string    `json:"url"`
	Title     string    `json:"title,omitempty"`
	MediaType string    `json:"mediaType"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	CreatedAt time.Time `json:"createdAt"`
}

// BrowserDriver executa uma ação no navegador da sandbox ligada (o Relay). A recusa que
// o agente entende vem como *BrowserError, e a sandbox sem navegador, como ErrNoBrowser.
type BrowserDriver interface {
	Browser(ctx context.Context, sandboxID, session string, req protocol.BrowserRequest) (protocol.BrowserReply, error)
}

// BrowserError é o que não deu certo no navegador, dito para o agente.
type BrowserError struct{ Message string }

func (e *BrowserError) Error() string { return e.Message }

// ErrNoBrowser é a sandbox que nasceu sem o navegador.
var ErrNoBrowser = &BrowserError{Message: "esta sandbox foi criada sem o navegador; ele vale nas sandboxes novas do blueprint que o liga"}

// UseBrowser liga o navegador das sandboxes. Sem ele, o agente não recebe as ferramentas.
func (s *Service) UseBrowser(b BrowserDriver) { s.browser = b }

// browserAllowed diz se uma sandbox do blueprint tem o navegador agora.
func (s *Service) browserAllowed(bp Blueprint, allowed SandboxPolicy) bool {
	return bp.Browser && allowed.Browser.Value && s.cfg.BrowserImage != ""
}

// AgentHasBrowser diz se o agente da sandbox recebe as ferramentas do navegador: ela
// precisa ter nascido com ele, e a regra de agora, deixar.
func (s *Service) AgentHasBrowser(ctx context.Context, sandboxID string) bool {
	if s.browser == nil {
		return false
	}
	sb, _, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return false
	}
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	return err == nil && sb.Browser && policy.Sandbox.Browser.Value
}

// AgentBrowse faz a ação que o agente pediu na página da sessão dele. O print que ela
// tira fica guardado para o dono; saved diz se ficou.
func (s *Service) AgentBrowse(ctx context.Context, sandboxID, session string, req protocol.BrowserRequest) (reply protocol.BrowserReply, saved bool, err error) {
	if err := req.Validate(); err != nil {
		return reply, false, &BrowserError{Message: strings.TrimPrefix(err.Error(), protocol.ErrInvalidMessage.Error()+": ")}
	}
	sb, _, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return reply, false, err
	}
	// A regra vale também para as sandboxes que já têm o navegador montado.
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return reply, false, err
	}
	if rule := policy.Sandbox.Browser; !rule.Value {
		return reply, false, &BrowserError{Message: rule.Origin.who() + " não deixa usar o navegador nas sandboxes"}
	}
	if s.browser == nil || !sb.Browser {
		return reply, false, ErrNoBrowser
	}
	if req.Action == protocol.BrowserScreenshot {
		if recent, err := s.store.Prints(ctx, sb.ID, s.now().Add(-time.Minute)); err == nil && len(recent) >= maxPrintsPerMinute {
			return reply, false, &BrowserError{Message: fmt.Sprintf("já foram %d prints no último minuto, o máximo; espere um pouco e tire só os que a pessoa precisa ver", maxPrintsPerMinute)}
		}
	}
	if !protocol.ValidID(session) {
		session = ""
	}
	if reply, err = s.browser.Browser(ctx, sb.ID, session, req); err != nil || req.Action != protocol.BrowserScreenshot {
		return reply, false, err
	}
	p, err := newPrint(sb.ID, session, reply, s.now())
	if err != nil {
		return protocol.BrowserReply{}, false, err
	}
	// O agente recebe a imagem mesmo que ela não fique guardada.
	if err := s.store.AddPrint(ctx, p, reply.Image, maxPrints); err != nil {
		s.log.WarnContext(ctx, "print não guardado", "sandbox", sb.ID, "erro", err)
		return reply, false, nil
	}
	return reply, true, nil
}

// newPrint confere a imagem, que vem da sandbox: o tipo é o que ela é, e não o que ela
// diz ser.
func newPrint(sandboxID, session string, reply protocol.BrowserReply, now time.Time) (Print, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(reply.Image))
	if err != nil || len(reply.Image) > protocol.MaxPrintSize || config.Width > maxPrintSide || config.Height > maxPrintSide {
		return Print{}, &BrowserError{Message: "a sandbox devolveu um print que não é uma imagem válida"}
	}
	return Print{
		ID: ids.Hex(16), SandboxID: sandboxID, Session: session, URL: printAddress(reply.URL), Title: printText(reply.Title, maxPrintTitle),
		MediaType: "image/" + format, Width: config.Width, Height: config.Height, CreatedAt: now.UTC(),
	}, nil
}

// printAddress tira do endereço o que pode levar um segredo.
func printAddress(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User, u.RawQuery, u.Fragment, u.RawFragment = nil, "", "", ""
	return printText(u.String(), maxPrintAddress)
}

// printText limpa um texto que veio da página.
func printText(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		if HiddenRune(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	if r := []rune(strings.TrimSpace(text)); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return strings.TrimSpace(text)
}

// Prints traz os prints da sandbox da pessoa, do mais novo para o mais antigo. Vale com
// a sandbox suspensa.
func (s *Service) Prints(ctx context.Context, user User, sandboxID string) ([]Print, error) {
	sb, since, err := s.printsOf(ctx, user, sandboxID)
	if err != nil {
		return nil, err
	}
	return s.store.Prints(ctx, sb.ID, since)
}

// PrintImage traz um print da sandbox da pessoa, com a imagem.
func (s *Service) PrintImage(ctx context.Context, user User, sandboxID, id string) (Print, []byte, error) {
	sb, since, err := s.printsOf(ctx, user, sandboxID)
	if err != nil {
		return Print{}, nil, err
	}
	return s.store.PrintImage(ctx, sb.ID, id, since)
}

// DeletePrint apaga um print antes do prazo.
func (s *Service) DeletePrint(ctx context.Context, user User, sandboxID, id string) error {
	sb, _, err := s.printsOf(ctx, user, sandboxID)
	if err != nil {
		return err
	}
	return s.store.DeletePrint(ctx, sb.ID, id)
}

// printsOf confere quem pede, com a regra dos anexos, e diz desde quando os prints valem:
// o vencido não aparece nem antes de a rotina o apagar.
func (s *Service) printsOf(ctx context.Context, user User, sandboxID string) (Sandbox, time.Time, error) {
	sb, err := s.Get(ctx, user, OpenSandbox, sandboxID)
	if err != nil {
		return Sandbox{}, time.Time{}, err
	}
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	return sb, policy.printsSince(s.now()), err
}

func (p Policy) printsSince(now time.Time) time.Time {
	return now.Add(-time.Duration(p.PrintKeep.Value) * time.Second)
}

// PrunePrints apaga os prints que passaram do prazo do time da sandbox deles.
func (s *Service) PrunePrints(ctx context.Context) error {
	policies, err := s.Policies(ctx)
	if err != nil {
		return err
	}
	teams, err := s.store.ListTeams(ctx)
	if err != nil {
		return err
	}
	errs := []error{s.store.PrunePrints(ctx, "", policies("").printsSince(s.now()))}
	for _, t := range teams {
		errs = append(errs, s.store.PrunePrints(ctx, t.ID, policies(t.ID).printsSince(s.now())))
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("apagando os prints vencidos: %w", err)
	}
	return nil
}
