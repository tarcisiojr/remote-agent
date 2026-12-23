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
	// Allows lê do gatilho, de novo a cada vez, o que ele deixa.
	Allows func(ctx context.Context) (TriggerPrints, error)
}

// ErrPrintAudience é a imagem que mais gente veria do que a pessoa leu.
var ErrPrintAudience = fmt.Errorf("%w: quem pode ver a imagem mudou desde que isto foi conferido; confira e publique de novo", ErrConflict)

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

// from são os MRs abertos do branch, como o servidor os conhece.
func (p printPlace) from(ctx context.Context, branch string) ([]PrintTarget, error) {
	list, err := p.provider.Images.OpenChanges(ctx, p.account.BaseURL, p.account.Token, p.project, branch)
	if err != nil {
		return nil, &SCMError{p.provider.ID, err}
	}
	out := []PrintTarget{}
	for _, change := range list {
		if change.Open && !change.Fork {
			out = append(out, p.target(change))
		}
	}
	return out, nil
}

func (p printPlace) target(c scm.Change) PrintTarget {
	return PrintTarget{Number: c.IID, Ref: p.provider.Mark + strconv.Itoa(c.IID), Title: shorten(c.Title, maxLinkTitle), URL: c.URL, Branch: c.SourceBranch}
}

// changes são os MRs abertos da sandbox: os dos branches das tarefas dela e, depois, os dos
// vínculos, que cobrem o branch que o agente criou numa sessão. O vínculo só sugere, porque o
// agente também grava um: o título, o endereço e o branch vêm do servidor de código.
func (s *Service) changes(ctx context.Context, sb Sandbox, p printPlace) ([]PrintTarget, error) {
	tasks, err := s.store.ListTasks(ctx, sb.OwnerID)
	if err != nil {
		return nil, err
	}
	branches := []string{}
	for _, t := range tasks {
		if t.SandboxID == sb.ID {
			branches = append(branches, t.Branch)
		}
	}
	out, seen := []PrintTarget{}, map[int]bool{}
	for _, branch := range append(branches, sb.Branch) {
		if branch == "" {
			continue
		}
		list, err := p.from(ctx, branch)
		if err != nil {
			return nil, err
		}
		for _, t := range list {
			if !seen[t.Number] {
				seen[t.Number] = true
				out = append(out, t)
			}
		}
	}
	links, err := s.store.ListLinks(ctx, sb.ID)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(links, func(a, b Link) int { return b.CreatedAt.Compare(a.CreatedAt) })
	for _, l := range links {
		if len(out) >= maxPrintTargets {
			break
		}
		path := scm.RepoPath(l.URL)
		n, err := strconv.Atoi(path[strings.LastIndex(path, "/")+1:])
		if l.Kind != LinkChange || err != nil || n <= 0 || seen[n] || !scm.SameHost(l.URL, p.account.BaseURL) || path != p.provider.Images.ChangePath(p.project, n) {
			continue
		}
		seen[n] = true
		change, err := p.provider.Client.GetChange(ctx, p.account.BaseURL, p.account.Token, p.project, n)
		if scm.StatusOf(err) == http.StatusNotFound {
			continue
		}
		if err != nil && !errors.Is(err, scm.ErrChangeNotReady) {
			return nil, &SCMError{p.provider.ID, err}
		}
		if change.Open && !change.Fork {
			out = append(out, p.target(change))
		}
	}
	return out[:min(len(out), maxPrintTargets)], nil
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
	place, err := s.imagePlace(ctx, sb)
	if err != nil {
		return PrintPost{}, err
	}
	targets, err := s.changes(ctx, sb, place)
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
		return PrintPost{}, ErrPrintAudience
	}
	footer := ""
	if place.account.TeamID != "" { // no servidor, o comentário aparece como o robô
		footer = authorship.PublishedFooter(user.Name)
	}
	return s.post(ctx, place, posting{
		sandbox: sb, actor: user, print: print, data: data, target: targets[i], audience: audience, widest: audience, since: since, detail: "pela pessoa",
		allowed: func(ctx context.Context) error {
			_, since, err := s.printsOf(ctx, user, sb.ID)
			if err == nil {
				_, err = s.store.PrintThumb(ctx, sb.ID, id, since)
			}
			return err
		},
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
	allowed, since, err := s.agentPublishes(ctx, sb, req)
	if err != nil {
		return PrintPost{}, err
	}
	print, data, err := s.store.PrintImage(ctx, sb.ID, req.PrintID, since)
	if errors.Is(err, ErrNotFound) || err == nil && (print.Session == "" || print.Session != req.Session) {
		return PrintPost{}, errNotYourPrint
	}
	if err != nil {
		return PrintPost{}, err
	}
	place, err := s.imagePlace(ctx, sb)
	if err != nil {
		return PrintPost{}, err
	}
	noChange := &BrowserError{Message: "a tarefa ainda não tem um " + place.provider.Change + " aberto a partir do branch " + req.Branch + "; abra-o com open_merge_request e publique depois"}
	if req.Branch == "" {
		return PrintPost{}, noChange
	}
	targets, err := place.from(ctx, req.Branch)
	if err != nil {
		return PrintPost{}, err
	}
	if len(targets) == 0 {
		return PrintPost{}, noChange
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
		sandbox: sb, actor: owner, print: print, data: data, target: targets[0], audience: audience, widest: allowed.Audience, since: since, byAgent: true, limit: allowed.Max,
		allowed: func(ctx context.Context) error {
			_, since, err := s.agentPublishes(ctx, sb, req)
			if err == nil {
				_, err = s.store.PrintThumb(ctx, sb.ID, print.ID, since)
			}
			return err
		},
		detail: "pelo agente " + s.AuthorDetail(ctx, sb.ID, req.Session),
		text:   func(image string) string { return rules.Compose(rules.Comment, mark, image, "") }, alt: req.Alt,
	})
}

var errNotYourPrint = &BrowserError{Message: "não há um print desta sessão com esse id; tire um com browser_screenshot"}

// agentPublishes confere o gatilho e as regras de agora, e diz desde quando os prints valem.
func (s *Service) agentPublishes(ctx context.Context, sb Sandbox, req AgentPrint) (TriggerPrints, time.Time, error) {
	allowed, err := req.Allows(ctx)
	if err != nil {
		return allowed, time.Time{}, err
	}
	rule, err := s.PublishesPrints(ctx, sb)
	if err != nil {
		return allowed, time.Time{}, err
	}
	if !rule.Value {
		return allowed, time.Time{}, &BrowserError{Message: rule.Origin.who() + " não deixa o agente publicar prints; a pessoa pode publicá-los pela sessão"}
	}
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	return allowed, policy.printsSince(s.now()), err
}

// imagePlace é o repositório da sandbox, se o servidor dele aceita imagens.
func (s *Service) imagePlace(ctx context.Context, sb Sandbox) (printPlace, error) {
	place, err := s.printPlace(ctx, sb)
	if err == nil && place.provider.Images == nil {
		err = fmt.Errorf("%w: %s", ErrInvalidInput, place.provider.NoImages)
	}
	return place, err
}

// posting é um print a caminho de um MR.
type posting struct {
	sandbox  Sandbox
	actor    User
	print    Print
	data     []byte
	target   PrintTarget
	audience scm.Audience
	// widest é a audiência mais aberta que a pessoa aceitou, e since, desde quando o print vale.
	widest  scm.Audience
	since   time.Time
	alt     string
	byAgent bool
	limit   int
	// allowed confere de novo se dá para publicar: o acesso, as regras e o print.
	allowed func(ctx context.Context) error
	// text monta o comentário em volta da imagem, e detail diz na auditoria quem publicou.
	text   func(image string) string
	detail string
}

// post reserva a vez, envia a imagem e comenta. O que se sabe que não saiu devolve a vez; na
// dúvida, ela fica gasta, e o pedido seguinte procura o comentário antes de fazer outro.
func (s *Service) post(ctx context.Context, p printPlace, in posting) (PrintPost, error) {
	data, format, err := redrawn(ctx, in.data)
	if errors.Is(err, errPrintImage) {
		err = fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if err != nil {
		return PrintPost{}, err
	}
	now := s.now().UTC()
	out, err := s.store.AddPrintPost(ctx, PrintPost{
		ID: ids.New("ppo-"), SandboxID: in.sandbox.ID, PrintID: in.print.ID, Ref: in.target.Ref, URL: in.target.URL, ByAgent: in.byAgent, CreatedAt: now,
	}, in.limit, in.since, now.Add(-postingTime))
	if err != nil {
		return PrintPost{}, err
	}
	base, token := p.account.BaseURL, p.account.Token
	address, saved := out.Upload, false
	if address == "" {
		address, err = s.upload(ctx, p, in, out.ID, scm.Image{Name: "print-" + ids.Hex(8) + "." + format, MediaType: "image/" + format, Data: data})
	} else if saved, err = p.provider.Images.Mentions(ctx, base, token, p.project, in.target.Number, address); err != nil {
		err = &SCMError{p.provider.ID, err}
	} else if !saved {
		err = s.mayPost(ctx, p, in)
	}
	if err != nil {
		return PrintPost{}, err
	}
	after := context.WithoutCancel(ctx)
	if !saved {
		text := in.text("![" + printAlt(in.alt, in.print.Title) + "](" + address + ")")
		if _, err := p.provider.Client.PutChangeNote(ctx, base, token, p.project, in.target.Number, "", text); err != nil {
			// Só uma recusa prova que o comentário não saiu: um 502 pode vir depois dele.
			what := "o comentário não foi confirmado, e a imagem enviada continua no servidor: " + address
			if notSent(err) {
				what = "o comentário foi recusado; " + s.undo(after, p, in, out.ID, address)
			}
			s.auditFailed(after, in, what)
			return PrintPost{}, &SCMError{p.provider.ID, err}
		}
	}
	s.Audit(after, in.actor, "print.publish", in.sandbox.ID, fmt.Sprintf("%s print=%s visível=%s %s%s", in.target.URL, in.print.ID, in.audience, in.detail, TeamAccountNote(p.account.Connection)))
	if err := s.store.FinishPrintPost(after, out.ID, s.now().UTC()); err != nil {
		s.log.ErrorContext(ctx, "o print saiu, e a sessão não vai mostrar isso", "sandbox", in.sandbox.ID, "erro", err)
	}
	return out, nil
}

// upload envia a imagem e registra que o comentário pode sair. Se algo mudou enquanto ela ia,
// ela é retirada: sem o comentário, ninguém a viu.
func (s *Service) upload(ctx context.Context, p printPlace, in posting, id string, img scm.Image) (string, error) {
	after := context.WithoutCancel(ctx)
	if err := s.mayPost(ctx, p, in); err != nil {
		s.dropPost(after, id)
		return "", err
	}
	address, err := p.provider.Images.UploadImage(ctx, p.account.BaseURL, p.account.Token, p.project, img)
	if err != nil {
		s.dropPost(after, id)
		if !notSent(err) {
			s.auditFailed(after, in, "sem comentário; a imagem "+img.Name+" pode ter sido enviada")
		}
		return "", &SCMError{p.provider.ID, err}
	}
	if err = s.mayPost(ctx, p, in); err == nil {
		err = s.store.SendPrintPost(after, id, address, s.now().UTC())
	}
	if err != nil {
		s.auditFailed(after, in, "algo mudou durante o envio, e o comentário não foi feito; "+s.undo(after, p, in, id, address))
		return "", err
	}
	return address, nil
}

// notSent diz se o servidor recusou o pedido, e por isso nada saiu.
func notSent(err error) bool { return scm.Refused(err) || errors.Is(err, scm.ErrRateLimited) }

// mayPost confere, logo antes de cada passo sem volta, se ainda dá para publicar.
func (s *Service) mayPost(ctx context.Context, p printPlace, in posting) error {
	if err := in.allowed(ctx); err != nil {
		return err
	}
	audience, err := p.audience(ctx)
	if err == nil && audience.Wider(in.widest) {
		err = ErrPrintAudience
	}
	return err
}

// undo devolve a vez, tenta retirar a imagem que ninguém chegou a ver e diz se conseguiu.
func (s *Service) undo(ctx context.Context, p printPlace, in posting, id, address string) string {
	s.dropPost(ctx, id)
	if err := p.provider.Images.DropImage(ctx, p.account.BaseURL, p.account.Token, p.project, address); err != nil {
		s.log.WarnContext(ctx, "a imagem ficou no servidor de código sem o comentário", "sandbox", in.sandbox.ID, "projeto", p.project, "erro", err)
		return "a imagem enviada ficou no servidor: " + address
	}
	return "a imagem enviada foi apagada"
}

func (s *Service) auditFailed(ctx context.Context, in posting, what string) {
	s.Audit(ctx, in.actor, "print.publish_failed", in.sandbox.ID, in.target.URL+" print="+in.print.ID+" "+what)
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
