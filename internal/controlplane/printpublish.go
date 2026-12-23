package controlplane

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/ids"
)

// Este arquivo põe um print no MR ou PR da sandbox: a pedido do dono ou, se o gatilho e as
// regras deixarem, pelo agente. Ver ADR 0047.

const (
	// maxPrintTargets é quantos MRs da sandbox se oferecem, dos mais novos.
	maxPrintTargets = 5
	maxPrintAlt     = 200
	// postingTime é quanto um envio pode levar: depois, o que parou no meio não impede outro.
	postingTime = 10 * time.Minute
)

// PrintTarget é um MR ou PR aberto que pode receber o print.
type PrintTarget struct {
	Number int    `json:"number"`
	Ref    string `json:"ref"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Branch string `json:"branch"`
}

// PrintTargets é onde o print pode sair e quem o veria.
type PrintTargets struct {
	// Change é como o servidor chama o pedido de revisão: "MR" ou "PR".
	Change string `json:"change,omitempty"`
	Server string `json:"server,omitempty"`
	// Project é o repositório que recebe a imagem.
	Project string `json:"project,omitempty"`
	// Audience é quem vê a imagem depois de publicada.
	Audience scm.Audience `json:"audience,omitempty"`
	// Account é a conta que assina o comentário, e TeamAccount diz que é de um time.
	Account     string `json:"account,omitempty"`
	TeamAccount bool   `json:"teamAccount,omitempty"`
	// Unavailable diz por que não dá para publicar aqui; vazio, dá.
	Unavailable string        `json:"unavailable,omitempty"`
	Targets     []PrintTarget `json:"targets"`
}

// PublishPrintRequest é o pedido do dono.
type PublishPrintRequest struct {
	// Number é o do MR, um dos que PrintTargets trouxe.
	Number int `json:"number"`
	// Alt descreve a imagem para quem não a vê.
	Alt string `json:"alt"`
	// Audience é quem a pessoa leu que veria a imagem. Se mudou, nada sai.
	Audience scm.Audience `json:"audience"`
}

// AgentPrint é o print que o agente pede para publicar.
type AgentPrint struct {
	PrintID, Alt string
	// Session é a sessão que pede: só os prints dela servem.
	Session string
	// Branch é o da tarefa: só o MR que sai dele serve.
	Branch string
	// Max é quantos o gatilho deixa em cada MR.
	Max int
}

// printPlace é o repositório da sandbox no servidor de código.
type printPlace struct {
	provider scm.Provider
	account  GitAccount
	project  string
}

func (s *Service) printPlace(ctx context.Context, sb Sandbox) (printPlace, error) {
	if sb.RepoURL == "" || sb.Locked() {
		return printPlace{}, fmt.Errorf("%w: esta sandbox não tem um repositório em que publicar", ErrInvalidInput)
	}
	p, account, err := s.repoAccount(ctx, sb)
	if err != nil {
		return printPlace{}, err
	}
	project, err := scm.ProjectPath(sb.RepoURL, account.BaseURL)
	if err != nil {
		return printPlace{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	return printPlace{p, account, project}, nil
}

func (p printPlace) audience(ctx context.Context) (scm.Audience, error) {
	audience, err := p.provider.Images.ImageAudience(ctx, p.account.BaseURL, p.account.Token, p.project)
	if err != nil {
		return "", &SCMError{p.provider.ID, err}
	}
	return audience, nil
}

// changes são os MRs abertos ligados à sandbox, dos mais novos. O vínculo só sugere, porque
// o agente também grava um: o título, o endereço e o branch vêm do servidor de código.
func (s *Service) changes(ctx context.Context, sb Sandbox, p printPlace) ([]PrintTarget, error) {
	links, err := s.store.ListLinks(ctx, sb.ID)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(links, func(a, b Link) int { return b.CreatedAt.Compare(a.CreatedAt) })
	out, seen := []PrintTarget{}, map[int]bool{}
	for _, l := range links {
		mark, number, ok := strings.Cut(l.Ref, p.provider.Mark)
		n, err := strconv.Atoi(number)
		if l.Kind != LinkChange || l.Source != p.provider.ID || !ok || mark != "" || err != nil || n <= 0 || seen[n] || !scm.SameHost(l.URL, p.account.BaseURL) {
			continue
		}
		if seen[n] = true; len(seen) > maxPrintTargets {
			break
		}
		change, err := p.provider.Client.GetChange(ctx, p.account.BaseURL, p.account.Token, p.project, n)
		if scm.StatusOf(err) == http.StatusNotFound {
			continue
		}
		if err != nil && !errors.Is(err, scm.ErrChangeNotReady) {
			return nil, &SCMError{p.provider.ID, err}
		}
		if change.Open && !change.Fork {
			out = append(out, PrintTarget{Number: n, Ref: p.provider.Mark + number, Title: shorten(change.Title, maxLinkTitle), URL: change.URL, Branch: change.SourceBranch})
		}
	}
	return out, nil
}

// PrintTargets diz à pessoa onde um print da sandbox dela pode sair e quem o veria.
func (s *Service) PrintTargets(ctx context.Context, user User, sandboxID string) (PrintTargets, error) {
	out := PrintTargets{Targets: []PrintTarget{}}
	sb, _, err := s.printsOf(ctx, user, sandboxID)
	if err != nil {
		return out, err
	}
	place, err := s.printPlace(ctx, sb)
	switch {
	case errors.Is(err, ErrInvalidInput):
		out.Unavailable = "esta sandbox não tem um repositório em que publicar"
		return out, nil
	case NoAccount(err):
		out.Unavailable = "nenhuma conta conectada é do servidor deste repositório"
		return out, nil
	case err != nil:
		return out, err
	}
	out.Change, out.Server, out.Project = place.provider.Change, place.provider.Name, place.project
	out.Account, out.TeamAccount = place.account.Username, place.account.TeamID != ""
	if place.provider.Images == nil {
		out.Unavailable = place.provider.NoImages
		return out, nil
	}
	if out.Audience, err = place.audience(ctx); err != nil {
		return out, err
	}
	out.Targets, err = s.changes(ctx, sb, place)
	return out, err
}

// PublishPrint põe um print no MR que o dono escolheu.
func (s *Service) PublishPrint(ctx context.Context, user User, sandboxID, id string, req PublishPrintRequest) (PrintPost, error) {
	sb, since, err := s.printsOf(ctx, user, sandboxID)
	if err != nil {
		return PrintPost{}, err
	}
	print, data, err := s.store.PrintImage(ctx, sb.ID, id, since)
	if err != nil {
		return PrintPost{}, err
	}
	place, targets, err := s.openPlace(ctx, sb)
	if err != nil {
		return PrintPost{}, err
	}
	i := slices.IndexFunc(targets, func(t PrintTarget) bool { return t.Number == req.Number })
	if i < 0 {
		return PrintPost{}, fmt.Errorf("%w: esse %s não está mais aberto ou não é desta sandbox", ErrConflict, place.provider.Change)
	}
	audience, err := place.audience(ctx)
	if err != nil {
		return PrintPost{}, err
	}
	if audience != req.Audience {
		return PrintPost{}, fmt.Errorf("%w: quem pode ver a imagem mudou desde que você abriu a tela; confira e publique de novo", ErrConflict)
	}
	footer := ""
	if place.account.TeamID != "" { // no servidor, o comentário aparece como o robô
		footer = authorship.PublishedFooter(user.Name)
	}
	return s.post(ctx, place, posting{
		sandbox: sb, actor: user, print: print, data: data, target: targets[i], audience: audience, detail: "pela pessoa",
		text: func(image string) string { return authorship.Compose(image, footer, "") }, alt: req.Alt,
	})
}

// PublishesPrints diz se as regras deixam o agente da sandbox publicar prints sozinho.
func (s *Service) PublishesPrints(ctx context.Context, sb Sandbox) (Toggle, error) {
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return Toggle{}, err
	}
	if rule := policy.Sandbox.Browser; !rule.Value {
		return rule, nil
	}
	return policy.Sandbox.PublishPrints, nil
}

// PublishAgentPrint põe no MR da tarefa um print que o agente escolheu entre os da sessão
// dele. Quem chama já conferiu que o gatilho deixa.
func (s *Service) PublishAgentPrint(ctx context.Context, sandboxID string, req AgentPrint) (PrintPost, error) {
	sb, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return PrintPost{}, err
	}
	allowed, err := s.PublishesPrints(ctx, sb)
	if err != nil {
		return PrintPost{}, err
	}
	if !allowed.Value {
		return PrintPost{}, &BrowserError{Message: allowed.Origin.who() + " não deixa o agente publicar prints; a pessoa pode publicá-los pela sessão"}
	}
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return PrintPost{}, err
	}
	print, data, err := s.store.PrintImage(ctx, sb.ID, req.PrintID, policy.printsSince(s.now()))
	if errors.Is(err, ErrNotFound) || err == nil && (print.Session == "" || print.Session != req.Session) {
		return PrintPost{}, &BrowserError{Message: "não há um print desta sessão com esse id; tire um com browser_screenshot"}
	}
	if err != nil {
		return PrintPost{}, err
	}
	place, targets, err := s.openPlace(ctx, sb)
	if err != nil {
		return PrintPost{}, err
	}
	i := slices.IndexFunc(targets, func(t PrintTarget) bool { return req.Branch != "" && t.Branch == req.Branch })
	if i < 0 {
		return PrintPost{}, &BrowserError{Message: "a tarefa ainda não tem um " + place.provider.Change + " aberto a partir do branch " + req.Branch + "; abra-o com open_merge_request e publique depois"}
	}
	audience, err := place.audience(ctx)
	if err != nil {
		return PrintPost{}, err
	}
	mark, rules := s.SessionMark(ctx, sb, req.Session), s.AuthorshipFor(ctx, sb.TeamID)
	if place.account.TeamID != "" {
		rules.Comment.Value = true
		mark = s.TeamMark(ctx, mark, owner)
	}
	return s.post(ctx, place, posting{
		sandbox: sb, actor: owner, print: print, data: data, target: targets[i], audience: audience, byAgent: true, limit: req.Max,
		detail: "pelo agente " + s.AuthorDetail(ctx, sb.ID, req.Session),
		text:   func(image string) string { return rules.Compose(rules.Comment, mark, image, "") }, alt: req.Alt,
	})
}

// openPlace é o repositório que aceita imagens, com os MRs abertos da sandbox.
func (s *Service) openPlace(ctx context.Context, sb Sandbox) (printPlace, []PrintTarget, error) {
	place, err := s.printPlace(ctx, sb)
	if err != nil {
		return place, nil, err
	}
	if place.provider.Images == nil {
		return place, nil, fmt.Errorf("%w: %s", ErrInvalidInput, place.provider.NoImages)
	}
	targets, err := s.changes(ctx, sb, place)
	return place, targets, err
}

// posting é um print a caminho de um MR.
type posting struct {
	sandbox  Sandbox
	actor    User
	print    Print
	data     []byte
	target   PrintTarget
	audience scm.Audience
	alt      string
	byAgent  bool
	limit    int
	// text monta o comentário em volta da imagem, e detail diz na auditoria quem publicou.
	text   func(image string) string
	detail string
}

// post reserva a vez, envia a imagem e comenta. O que se sabe que não saiu devolve a vez;
// na dúvida, ela fica gasta, para um pedido repetido não publicar de novo.
func (s *Service) post(ctx context.Context, p printPlace, in posting) (PrintPost, error) {
	data, format, err := redrawn(in.data)
	if err != nil {
		return PrintPost{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	now := s.now().UTC()
	out := PrintPost{ID: ids.New("ppo-"), SandboxID: in.sandbox.ID, PrintID: in.print.ID, Ref: in.target.Ref, URL: in.target.URL, ByAgent: in.byAgent, CreatedAt: now}
	if err := s.store.AddPrintPost(ctx, out, in.limit, now.Add(-postingTime)); err != nil {
		return PrintPost{}, err
	}
	base, token := p.account.BaseURL, p.account.Token
	address, err := p.provider.Images.UploadImage(ctx, base, token, p.project, scm.Image{
		Name: "print-" + ids.Hex(8) + "." + format, MediaType: "image/" + format, Data: data,
	})
	after := context.WithoutCancel(ctx)
	if err != nil {
		s.dropPost(after, out.ID)
		return PrintPost{}, &SCMError{p.provider.ID, err}
	}
	text := in.text("![" + printAlt(in.alt, in.print.Title) + "](" + address + ")")
	if _, err := p.provider.Client.PutChangeNote(ctx, base, token, p.project, in.target.Number, "", text); err != nil {
		if scm.StatusOf(err) != 0 {
			s.dropPost(after, out.ID)
			if left := p.provider.Images.DropImage(after, base, token, p.project, address); left != nil {
				s.log.WarnContext(ctx, "a imagem ficou no servidor de código sem o comentário", "sandbox", in.sandbox.ID, "projeto", p.project, "erro", left)
			}
		}
		s.Audit(after, in.actor, "print.publish_failed", in.sandbox.ID, in.target.URL+" a imagem foi enviada, e o comentário não foi confirmado")
		return PrintPost{}, &SCMError{p.provider.ID, err}
	}
	s.Audit(after, in.actor, "print.publish", in.sandbox.ID, fmt.Sprintf("%s print=%s visível=%s %s%s", in.target.URL, in.print.ID, in.audience, in.detail, TeamAccountNote(p.account.Connection)))
	if err := s.store.FinishPrintPost(after, out.ID, s.now().UTC()); err != nil {
		s.log.ErrorContext(ctx, "o print saiu, e a sessão não vai mostrar isso", "sandbox", in.sandbox.ID, "erro", err)
	}
	return out, nil
}

func (s *Service) dropPost(ctx context.Context, id string) {
	if err := s.store.DropPrintPost(ctx, id); err != nil {
		s.log.WarnContext(ctx, "a vez de um print que não saiu continua gasta", "publicação", id, "erro", err)
	}
}

// printAlt é a descrição da imagem, que vem da pessoa, do agente ou da página. Só letras,
// números e pontuação simples passam: nada nela vira Markdown, menção ou link.
func printAlt(text, title string) string {
	for _, option := range []string{text, title, "Print da aplicação"} {
		option = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || strings.ContainsRune(".,;?%", r) {
				return r
			}
			return ' '
		}, option)), " ")
		if option != "" {
			return printText(option, maxPrintAlt)
		}
	}
	return ""
}
