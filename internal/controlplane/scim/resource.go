package scim

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
)

// Os nomes do padrão.
const (
	MediaType = "application/scim+json"

	userSchema       = "urn:ietf:params:scim:schemas:core:2.0:User"
	enterpriseSchema = "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"
	listSchema       = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	patchSchema      = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
	errorSchema      = "urn:ietf:params:scim:api:messages:2.0:Error"

	// maxText é o maior valor guardado de um campo.
	maxText = 256
	// maxOperations é quantas mudanças um PATCH traz.
	maxOperations = 100
)

// Os motivos de erro do padrão (RFC 7644, 3.12).
const (
	invalidFilter = "invalidFilter"
	invalidPath   = "invalidPath"
	invalidSyntax = "invalidSyntax"
	invalidValue  = "invalidValue"
	mutability    = "mutability"
	noTarget      = "noTarget"
	uniqueness    = "uniqueness"
)

// Error é uma recusa do SCIM. O texto vai para o provedor.
type Error struct {
	Status int
	Type   string // scimType, ou vazio
	Detail string
	Retry  time.Duration // quando tentar de novo; zero não diz
}

func (e *Error) Error() string { return e.Detail }

// MarshalJSON escreve o erro como o padrão manda, com o status em texto.
func (e *Error) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Schemas []string `json:"schemas"`
		Status  string   `json:"status"`
		Type    string   `json:"scimType,omitempty"`
		Detail  string   `json:"detail"`
	}{[]string{errorSchema}, fmt.Sprint(e.Status), e.Type, e.Detail})
}

func bad(kind, format string, args ...any) error {
	return &Error{Status: 400, Type: kind, Detail: fmt.Sprintf(format, args...)}
}

// AsError traduz um erro do domínio; nil é um erro interno, que não se conta ao provedor.
func AsError(err error) *Error {
	var own *Error
	switch {
	case errors.As(err, &own):
		return own
	case errors.Is(err, ErrToken):
		return &Error{Status: 401, Detail: err.Error()}
	case errors.Is(err, cp.ErrNotFound):
		return &Error{Status: 404, Detail: "não encontrado"}
	case errors.Is(err, cp.ErrDirectoryBrake):
		return &Error{Status: 429, Detail: err.Error() + "; quem administra a plataforma foi avisado", Retry: 10 * time.Minute}
	case errors.Is(err, cp.ErrLastAdmin):
		return &Error{Status: 409, Detail: "esta pessoa é o último administrador que consegue entrar na plataforma; escolha outro antes"}
	case errors.Is(err, cp.ErrConflict):
		return &Error{Status: 409, Type: uniqueness, Detail: "já existe uma pessoa com este userName ou externalId"}
	}
	return nil
}

// flag aceita também "True" e "False": há provedores que mandam active como texto.
type flag bool

func (f *flag) UnmarshalJSON(data []byte) error {
	switch strings.ToLower(strings.Trim(string(data), `"`)) {
	case "true":
		*f = true
	case "false":
		*f = false
	default:
		return errors.New("não é verdadeiro nem falso")
	}
	return nil
}

type nameBody struct {
	Formatted  string `json:"formatted,omitempty"`
	GivenName  string `json:"givenName,omitempty"`
	FamilyName string `json:"familyName,omitempty"`
}

type emailBody struct {
	Value   string `json:"value"`
	Type    string `json:"type,omitempty"`
	Primary flag   `json:"primary,omitempty"`
}

// userBody é uma pessoa no JSON do padrão. O que ela tem a mais é aceito e não é guardado: a
// resposta mostra o que ficou.
type userBody struct {
	ExternalID  *string     `json:"externalId"`
	UserName    string      `json:"userName"`
	DisplayName string      `json:"displayName"`
	Name        nameBody    `json:"name"`
	Emails      []emailBody `json:"emails"`
	Active      *flag       `json:"active"`
}

func primary(emails []emailBody) string {
	for _, e := range emails {
		if e.Primary {
			return e.Value
		}
	}
	if len(emails) > 0 {
		return emails[0].Value
	}
	return ""
}

func parseUser(raw []byte) (userBody, error) {
	var b userBody
	if err := json.Unmarshal(raw, &b); err != nil {
		return b, bad(invalidSyntax, "o corpo não é uma pessoa em JSON, como o padrão descreve")
	}
	return b, nil
}

// put troca tudo o que o provedor manda. O que falta em active e externalId fica como está:
// um campo esquecido não religa ninguém.
func (b userBody) put(u *cp.DirectoryUser) error {
	u.UserName = b.UserName
	u.Profile = cp.DirectoryProfile{DisplayName: b.DisplayName, Formatted: b.Name.Formatted, GivenName: b.Name.GivenName, FamilyName: b.Name.FamilyName, Email: primary(b.Emails)}
	if b.Active != nil {
		setActive(u, bool(*b.Active))
	}
	if b.ExternalID != nil {
		return setExternalID(u, *b.ExternalID)
	}
	return nil
}

// setActive é o provedor dizendo se quer a pessoa: responde também pela que veio de um backup.
func setActive(u *cp.DirectoryUser, active bool) { u.Active, u.Restored = active, false }

func setExternalID(u *cp.DirectoryUser, id string) error {
	if u.AccountID != "" && id != u.ExternalID {
		return bad(mutability, "o externalId não muda depois de a pessoa ter uma conta; apague-a e crie outra")
	}
	u.ExternalID = id
	return nil
}

// clean diz se o texto cabe em limit e não tem nada escondido nem espaço nas pontas.
func clean(text string, limit int) bool {
	return utf8.ValidString(text) && utf8.RuneCountInString(text) <= limit && strings.TrimSpace(text) == text &&
		!strings.ContainsFunc(text, func(r rune) bool { return r < ' ' || cp.HiddenRune(r) })
}

func check(u cp.DirectoryUser) error {
	if u.UserName == "" || !clean(u.UserName, maxText) {
		return bad(invalidValue, "userName é obrigatório, com até %d caracteres", maxText)
	}
	if u.ExternalID == "" || !clean(u.ExternalID, maxText) {
		return bad(invalidValue, "externalId é obrigatório, com até %d caracteres: é ele que liga a pessoa à conta dela no login", maxText)
	}
	for _, text := range []string{u.Profile.DisplayName, u.Profile.Formatted, u.Profile.GivenName, u.Profile.FamilyName, u.Profile.Email} {
		if !clean(strings.TrimSpace(text), maxText) {
			return bad(invalidValue, "o nome e o e-mail têm até %d caracteres, sem quebra de linha", maxText)
		}
	}
	return nil
}

// Meta diz de onde vem um recurso.
type Meta struct {
	ResourceType string     `json:"resourceType"`
	Created      *time.Time `json:"created,omitempty"`
	LastModified *time.Time `json:"lastModified,omitempty"`
	Location     string     `json:"location"`
}

// User é a resposta: só o que o provedor mandou, e nada da conta.
type User struct {
	Schemas     []string    `json:"schemas"`
	ID          string      `json:"id"`
	ExternalID  string      `json:"externalId"`
	UserName    string      `json:"userName"`
	DisplayName string      `json:"displayName,omitempty"`
	Name        *nameBody   `json:"name,omitempty"`
	Emails      []emailBody `json:"emails,omitempty"`
	Active      bool        `json:"active"`
	Meta        Meta        `json:"meta"`
}

func (c Caller) user(u cp.DirectoryUser, base string) User {
	out := User{
		Schemas: []string{userSchema}, ID: u.ID, ExternalID: u.ExternalID, UserName: u.UserName, DisplayName: u.Profile.DisplayName, Active: u.Active,
		Meta: Meta{ResourceType: "User", Created: &u.CreatedAt, LastModified: &u.UpdatedAt, Location: base + "/Users/" + u.ID},
	}
	if n := (nameBody{u.Profile.Formatted, u.Profile.GivenName, u.Profile.FamilyName}); n != (nameBody{}) {
		out.Name = &n
	}
	if u.Profile.Email != "" {
		out.Emails = []emailBody{{Value: u.Profile.Email, Type: "work", Primary: true}}
	}
	return out
}

// List é a resposta de uma busca.
type List struct {
	Schemas      []string `json:"schemas"`
	TotalResults int      `json:"totalResults"`
	StartIndex   int      `json:"startIndex"`
	ItemsPerPage int      `json:"itemsPerPage"`
	Resources    any      `json:"Resources"`
}

func listOf[T any](items []T, total, start int) List {
	return List{Schemas: []string{listSchema}, TotalResults: total, StartIndex: start, ItemsPerPage: len(items), Resources: items}
}
