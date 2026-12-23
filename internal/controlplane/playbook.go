package controlplane

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// ProfilePlaybook é o item que guarda um pedido pronto, com campos a preencher. Não
// vai para as sandboxes: só vale quando alguém o escolhe.
const ProfilePlaybook = "playbook"

// Arquivos em que um playbook fica guardado, com as versões dos perfis: o texto, para
// o histórico ser legível, e o resto.
const (
	playbookText = "playbook.md"
	playbookData = "playbook.json"
)

// Limites de um playbook. O pedido pronto vai na linha de comando do agente, que
// precisa caber nos 16 KB do tmux.
const (
	MaxPlaybookName        = 80
	maxPlaybookDescription = 300
	maxPlaybookFields      = 20
	maxPlaybookOptions     = 30
	maxPlaybookOption      = 200
	maxPlaybookValue       = 4000
	MaxFirstPrompt         = 8000
	maxFirstPromptBytes    = 10 << 10
)

// Tipos de campo.
const (
	FieldText   = "text"
	FieldChoice = "choice"
)

// PlaybookField é um campo a preencher, citado no texto como {{key}}.
type PlaybookField struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Options  []string `json:"options,omitempty"`
	Required bool     `json:"required"`
	Initial  string   `json:"initial,omitempty"`
}

// Playbook é um pedido reutilizável. RepoURL, Blueprint e Agent são sugestões: quem
// usa só os aproveita se já puder escolhê-los.
type Playbook struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Text        string          `json:"text"`
	Fields      []PlaybookField `json:"fields"`
	RepoURL     string          `json:"repoUrl,omitempty"`
	Blueprint   string          `json:"blueprint,omitempty"`
	Agent       string          `json:"agent,omitempty"`
}

var (
	placeholder  = regexp.MustCompile(`\{\{[ \t]*([^{}\n]*?)[ \t]*\}\}`)
	fieldKey     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	suggestionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
)

func playbookError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, args...))
}

// line confere um texto de uma linha, que aparece como rótulo na tela e no pedido.
func line(what, text string, limit int) error {
	if utf8.RuneCountInString(text) > limit || !utf8.ValidString(text) || strings.ContainsAny(text, "\n\t") || strings.ContainsFunc(text, HiddenRune) {
		return playbookError("%s vai até %d caracteres, numa linha e sem caracteres invisíveis", what, limit)
	}
	return nil
}

func plainText(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
}

// Clean apara o playbook e confere o formato dele.
func (p Playbook) Clean() (Playbook, error) {
	p.Name, p.Description, p.Text = strings.TrimSpace(p.Name), strings.TrimSpace(p.Description), plainText(p.Text)
	p.RepoURL, p.Blueprint, p.Agent = strings.TrimSpace(p.RepoURL), strings.TrimSpace(p.Blueprint), strings.TrimSpace(p.Agent)
	if p.Name == "" {
		return p, playbookError("dê um nome ao playbook")
	}
	if err := cmp.Or(line("o nome", p.Name, MaxPlaybookName), line("a descrição", p.Description, maxPlaybookDescription), ValidateRepoURL(p.RepoURL)); err != nil {
		return p, err
	}
	for _, id := range []string{p.Blueprint, p.Agent} {
		if id != "" && !suggestionID.MatchString(id) {
			return p, playbookError("%q não é um blueprint ou agente válido", id)
		}
	}
	if p.Text == "" {
		return p, playbookError("escreva o pedido")
	}
	if err := CheckFirstPrompt(p.Text); err != nil {
		return p, err
	}
	if len(p.Fields) > maxPlaybookFields {
		return p, playbookError("um playbook tem até %d campos", maxPlaybookFields)
	}
	fields, known := make([]PlaybookField, 0, len(p.Fields)), map[string]bool{}
	for _, f := range p.Fields {
		f, err := f.clean()
		if err != nil {
			return p, err
		}
		if known[f.Key] {
			return p, playbookError("há dois campos {{%s}}", f.Key)
		}
		known[f.Key] = true
		fields = append(fields, f)
	}
	p.Fields = fields
	used := map[string]bool{}
	for _, m := range placeholder.FindAllStringSubmatch(p.Text, -1) {
		if !known[m[1]] {
			return p, playbookError("o texto cita {{%s}}, que não está entre os campos", m[1])
		}
		used[m[1]] = true
	}
	for _, f := range p.Fields {
		if !used[f.Key] {
			return p, playbookError("o campo %q não aparece no texto; ponha {{%s}} onde ele entra", f.Label, f.Key)
		}
	}
	return p, nil
}

func (f PlaybookField) clean() (PlaybookField, error) {
	f.Key, f.Label, f.Initial = strings.TrimSpace(f.Key), strings.TrimSpace(f.Label), plainText(f.Initial)
	if !fieldKey.MatchString(f.Key) {
		return f, playbookError("o nome do campo %q aceita letras minúsculas sem acento, números e _, começando por letra", f.Key)
	}
	f.Label = cmp.Or(f.Label, f.Key)
	if err := line("o rótulo do campo", f.Label, MaxPlaybookName); err != nil {
		return f, err
	}
	if strings.ContainsAny(f.Label, `<>"`) { // ele identifica os dados de terceiros no pedido
		return f, playbookError("o rótulo %q não pode ter aspas nem os sinais < e >", f.Label)
	}
	switch f.Type {
	case FieldText:
		f.Options = nil
	case FieldChoice:
		options := []string{}
		for _, o := range f.Options {
			if o = strings.TrimSpace(o); o == "" || slices.Contains(options, o) {
				return f, playbookError("as opções do campo %q não podem ser vazias nem repetidas", f.Label)
			}
			if err := line("cada opção", o, maxPlaybookOption); err != nil {
				return f, err
			}
			options = append(options, o)
		}
		if len(options) < 2 || len(options) > maxPlaybookOptions {
			return f, playbookError("o campo %q precisa de 2 a %d opções", f.Label, maxPlaybookOptions)
		}
		f.Options = options
	default:
		return f, playbookError("o campo %q é de texto (text) ou de escolha (choice)", f.Label)
	}
	return f, f.accepts(f.Initial)
}

// accepts confere um valor; vazio passa, porque a falta dele se confere no uso.
func (f PlaybookField) accepts(value string) error {
	switch {
	case value == "":
		return nil
	case f.Type == FieldChoice && !slices.Contains(f.Options, value):
		return playbookError("%q não é uma opção do campo %q", value, f.Label)
	case !utf8.ValidString(value) || strings.ContainsFunc(value, HiddenRune):
		return playbookError("o campo %q tem caracteres invisíveis", f.Label)
	case utf8.RuneCountInString(value) > maxPlaybookValue:
		return playbookError("o campo %q vai até %d caracteres", f.Label, maxPlaybookValue)
	}
	return nil
}

// Render monta o pedido com os valores. Um valor nunca é lido como parte do modelo:
// {{campo}} dentro dele fica como está. replaced diz o que entra no lugar de um campo
// sem ser um valor da pessoa, e pode ser nil.
func (p Playbook) Render(values, replaced map[string]string) (string, error) {
	final := map[string]string{}
	for _, f := range p.Fields {
		if text, ok := replaced[f.Key]; ok {
			final[f.Key] = text
			continue
		}
		value, given := values[f.Key]
		if value = plainText(value); !given {
			value = f.Initial
		}
		if value == "" && f.Required {
			return "", playbookError("preencha o campo %q", f.Label)
		}
		if err := f.accepts(value); err != nil {
			return "", err
		}
		final[f.Key] = value
	}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if _, ok := final[key]; !ok {
			return "", playbookError("o playbook não tem o campo %q", key)
		}
	}
	return strings.TrimSpace(placeholder.ReplaceAllStringFunc(p.Text, func(m string) string {
		return final[placeholder.FindStringSubmatch(m)[1]]
	})), nil
}

// Files é o playbook como as versões dos perfis o guardam.
func (p Playbook) Files() map[string]string {
	text := p.Text
	p.Text = ""
	data, _ := json.MarshalIndent(p, "", "  ") // só textos e listas: não falha
	return map[string]string{playbookText: text, playbookData: string(data)}
}

// PlaybookOf lê o playbook guardado num item.
func PlaybookOf(item ProfileItem) (Playbook, error) {
	var p Playbook
	if item.Kind != ProfilePlaybook {
		return p, ErrNotFound
	}
	if err := json.Unmarshal([]byte(item.Files[playbookData]), &p); err != nil {
		return p, fmt.Errorf("lendo o playbook %s: %w", item.ID, err)
	}
	p.Text = item.Files[playbookText]
	return p, nil
}

// O que um campo recebe do evento que aciona um gatilho.
const (
	FromTitle = "title"
	FromBody  = "body"
	FromURL   = "url"
)

// EventPart é como cada parte do evento se chama na mensagem ao agente.
func EventPart(source string) string {
	return map[string]string{FromTitle: "título", FromBody: "texto", FromURL: "endereço"}[source]
}

// EventSources são as partes de um evento que um campo pode receber.
var EventSources = []string{FromTitle, FromBody, FromURL}

// TriggerPlaybook é o playbook de um gatilho ou agendamento, preso a uma versão. O
// conteúdo vai junto: mudar, apagar ou perder de vista o original não muda o que roda
// sozinho.
type TriggerPlaybook struct {
	ID      string            `json:"id"`
	Version int               `json:"version"`
	Values  map[string]string `json:"values"`
	// Event diz quais campos vêm do evento, e de que parte dele.
	Event map[string]string `json:"event"`
	// Content é o playbook naquela versão. Quem escolhe não o envia.
	Content Playbook `json:"content"`
}

// SamePlaybook diz se os dois seguem a mesma versão do mesmo playbook, ou nenhum.
func (t Trigger) SamePlaybook(o Trigger) bool {
	if t.Playbook == nil || o.Playbook == nil {
		return t.Playbook == o.Playbook
	}
	return t.Playbook.ID == o.Playbook.ID && t.Playbook.Version == o.Playbook.Version
}

// Instructions monta as instruções do gatilho. O que vem do evento é de terceiros:
// no lugar do campo entra só a indicação de onde achá-lo.
func (t TriggerPlaybook) Instructions() (string, error) {
	pointers := map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(t.Event)) {
		i := slices.IndexFunc(t.Content.Fields, func(f PlaybookField) bool { return f.Key == key })
		if i < 0 {
			return "", playbookError("o playbook não tem o campo %q", key)
		}
		if !slices.Contains(EventSources, t.Event[key]) {
			return "", playbookError("um campo recebe do evento o título (title), o texto (body) ou o endereço (url)")
		}
		if t.Content.Fields[i].Type != FieldText {
			return "", playbookError("o campo %q é de escolha, e não pode vir do evento", t.Content.Fields[i].Label)
		}
		if t.Values[key] != "" {
			return "", playbookError("o campo %q tem um valor ou vem do evento, e não os dois", t.Content.Fields[i].Label)
		}
		pointers[key] = fmt.Sprintf(`[campo "%s": o %s do evento, em dados_de_terceiros nesta mensagem]`, t.Content.Fields[i].Label, EventPart(t.Event[key]))
	}
	return t.Content.Render(t.Values, pointers)
}

// CheckFirstPrompt confere a primeira mensagem de uma sessão, escrita pela pessoa.
func CheckFirstPrompt(text string) error {
	switch {
	case utf8.RuneCountInString(text) > MaxFirstPrompt || len(text) > maxFirstPromptBytes:
		return playbookError("o pedido pode ter até %d caracteres; acentos e emojis contam mais", MaxFirstPrompt)
	case !utf8.ValidString(text) || strings.ContainsFunc(text, HiddenRune):
		return playbookError("o pedido tem caracteres que não aparecem para quem lê; tire-os e tente de novo")
	case text != "" && strings.ContainsRune("-/!", rune(text[0])):
		// Seriam uma opção da linha de comando ou um comando do agente.
		return playbookError("o pedido não pode começar com %q", text[:1])
	}
	return nil
}

// PlaybookStore guarda o que os playbooks têm a mais que os outros itens.
type PlaybookStore interface {
	// CountPlaybookUse soma um uso, sem dizer de quem. ErrNotFound se ele não existe mais.
	CountPlaybookUse(ctx context.Context, id string) error
	// PlaybookTriggers traz os gatilhos e agendamentos que usam o playbook.
	PlaybookTriggers(ctx context.Context, id string) ([]Trigger, error)
}

// FirstPrompt é o pedido com que a primeira sessão de uma sandbox começa.
type FirstPrompt struct {
	Text string `json:"text"`
	// Agent é o que o playbook sugeriu; vazio, nenhum. Quem abre a sessão decide.
	Agent string `json:"agent,omitempty"`
}

// FirstPromptStore guarda o pedido com que a primeira sessão de uma sandbox começa.
type FirstPromptStore interface {
	// FirstPrompt devolve ErrNotFound se não há pedido, ou se ele já foi usado.
	FirstPrompt(ctx context.Context, sandboxID string) (FirstPrompt, error)
	SetFirstPrompt(ctx context.Context, sandboxID string, p FirstPrompt) error
	// TakeFirstPrompt retira o pedido, para uma sessão só; ErrNotFound se outra o levou.
	TakeFirstPrompt(ctx context.Context, sandboxID string) (FirstPrompt, error)
}

// cleanFirstPrompt confere o pedido que chegou com uma sandbox ou sessão nova. Um token
// de API não manda o agente fazer nada: é da pessoa, que leu o texto.
func cleanFirstPrompt(user User, text string) (string, error) {
	text = plainText(text)
	if text != "" && user.Token != nil {
		return "", ErrTokenForbidden
	}
	return text, CheckFirstPrompt(text)
}

// FirstPrompt é o pedido que a sandbox da pessoa ainda não recebeu.
func (s *Service) FirstPrompt(ctx context.Context, user User, sandboxID string) (FirstPrompt, error) {
	sb, err := s.Get(ctx, user, OpenSandbox, sandboxID)
	if err != nil {
		return FirstPrompt{}, err
	}
	return s.store.FirstPrompt(ctx, sb.ID)
}

// WithPrompt faz a sessão começar com o pedido da pessoa.
func (s *Service) WithPrompt(user User, launch AgentLaunch, text string) (AgentLaunch, error) {
	text, err := cleanFirstPrompt(user, text)
	switch {
	case err != nil:
		return AgentLaunch{}, err
	case text == "":
		return launch, nil
	case launch.agent.Prompt == PromptNone:
		return AgentLaunch{}, playbookError("este agente não recebe uma mensagem ao abrir; copie o pedido e cole no terminal")
	}
	launch.Command = withPrompt(launch.agent, launch.Command, text)
	return launch, nil
}

// TakeFirstPrompt retira o pedido guardado antes de a sessão abrir: duas ao mesmo tempo
// não o recebem. giveBack o devolve se a sessão não abrir.
func (s *Service) TakeFirstPrompt(ctx context.Context, sandboxID string) (text string, giveBack func(), err error) {
	p, err := s.store.TakeFirstPrompt(ctx, sandboxID)
	if errors.Is(err, ErrNotFound) {
		err = fmt.Errorf("%w: o pedido desta sandbox já foi usado", ErrConflict)
	}
	if err != nil {
		return "", nil, err
	}
	return p.Text, func() {
		// A pessoa pode ter desistido de esperar, e o pedido continua dela.
		if err := s.store.SetFirstPrompt(context.WithoutCancel(ctx), sandboxID, p); err != nil {
			s.log.ErrorContext(ctx, "o pedido da sandbox se perdeu com a sessão que não abriu", "sandbox", sandboxID, "erro", err)
		}
	}, nil
}
