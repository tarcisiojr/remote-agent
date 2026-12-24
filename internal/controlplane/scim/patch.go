package scim

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"

	cp "remote-agents/internal/controlplane"
)

type operation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

func parsePatch(raw []byte) ([]operation, error) {
	var b struct {
		Schemas    []string    `json:"schemas"`
		Operations []operation `json:"Operations"`
	}
	if err := json.Unmarshal(raw, &b); err != nil || !slices.Contains(b.Schemas, patchSchema) {
		return nil, bad(invalidSyntax, "o corpo não é um PatchOp em JSON, como o padrão descreve")
	}
	if len(b.Operations) == 0 || len(b.Operations) > maxOperations {
		return nil, bad(invalidValue, "um PATCH traz de 1 a %d operações", maxOperations)
	}
	return b.Operations, nil
}

// notKept são os campos do padrão que a plataforma aceita e não guarda, também os que falam de
// papel: o SCIM não dá nem tira o de ninguém.
var notKept = []string{
	"nickname", "profileurl", "title", "usertype", "preferredlanguage", "locale", "timezone", "password",
	"phonenumbers", "ims", "photos", "addresses", "entitlements", "roles", "x509certificates",
}

// filtered é um caminho com filtro, como emails[type eq "work"].value.
var filtered = regexp.MustCompile(`^([a-z0-9]+)\[(.*)\](?:\.([a-z]+))?$`)

// mainEmail é o filtro que os provedores usam para o e-mail que guardamos.
var mainEmail = regexp.MustCompile(`^(?:type\s+eq\s+"work"|primary\s+eq\s+"?true"?)$`)

// patch aplica as operações, na ordem. Um erro no meio não deixa nada valendo.
func patch(u *cp.DirectoryUser, ops []operation) error {
	for _, op := range ops {
		kind := strings.ToLower(op.Op)
		if kind != "add" && kind != "replace" && kind != "remove" {
			return bad(invalidSyntax, "a operação %q não existe; são add, replace e remove", op.Op)
		}
		if op.Path != "" {
			if err := apply(u, kind, op.Path, op.Value); err != nil {
				return err
			}
			continue
		}
		if kind == "remove" {
			return bad(noTarget, "remove precisa de um caminho (path)")
		}
		if err := applyAll(u, kind, op.Value, true); err != nil {
			return err
		}
	}
	return nil
}

// applyAll aplica um objeto com vários campos. outer diz que o esquema central ainda pode vir
// dentro dele, com os campos: só uma vez.
func applyAll(u *cp.DirectoryUser, kind string, value json.RawMessage, outer bool) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(value, &fields) != nil || fields == nil {
		return bad(invalidValue, "sem o caminho (path) de um campo, value é um objeto com os campos")
	}
	for _, path := range slices.Sorted(maps.Keys(fields)) {
		low := strings.ToLower(path)
		if low == "schemas" || low == "id" || low == "meta" {
			continue // repetidos do recurso, e não um pedido de mudança
		}
		if low == strings.ToLower(userSchema) && !outer {
			return bad(invalidPath, "o esquema da pessoa vem dentro dele mesmo")
		}
		if err := apply(u, kind, path, fields[path]); err != nil {
			return err
		}
	}
	return nil
}

func apply(u *cp.DirectoryUser, kind, original string, value json.RawMessage) error {
	path := strings.ToLower(strings.TrimSpace(original))
	if path == strings.ToLower(userSchema) {
		if kind == "remove" {
			return bad(noTarget, "remove precisa do caminho de um campo")
		}
		return applyAll(u, kind, value, false)
	}
	path = strings.TrimPrefix(path, strings.ToLower(userSchema)+":")
	if strings.HasPrefix(path, "urn:") {
		return nil // uma extensão, que não guardamos: como no POST e no PUT
	}
	remove := kind == "remove"
	text := func(to *string) error {
		*to = ""
		if remove || string(value) == "null" {
			return nil
		}
		if json.Unmarshal(value, to) != nil {
			return bad(invalidValue, "o valor de %q é um texto", original)
		}
		return nil
	}
	attribute, _, _ := strings.Cut(path, ".")
	if m := filtered.FindStringSubmatch(path); m != nil {
		if attribute = m[1]; attribute == "emails" {
			if !mainEmail.MatchString(m[2]) {
				return nil // guardamos um e-mail só
			}
			path = "emails"
			if m[3] == "value" {
				return text(&u.Profile.Email)
			}
			if m[3] != "" {
				return nil // o tipo do e-mail, por exemplo
			}
		}
	}
	switch path {
	case "active":
		var active flag
		if remove || json.Unmarshal(value, &active) != nil {
			return bad(invalidValue, "active é verdadeiro ou falso, e não se remove")
		}
		setActive(u, bool(active))
		return nil
	case "username":
		return text(&u.UserName)
	case "externalid":
		var id string
		if err := text(&id); err != nil {
			return err
		}
		return setExternalID(u, id)
	case "displayname":
		return text(&u.Profile.DisplayName)
	case "name.formatted":
		return text(&u.Profile.Formatted)
	case "name.givenname":
		return text(&u.Profile.GivenName)
	case "name.familyname":
		return text(&u.Profile.FamilyName)
	case "name":
		n := nameBody{u.Profile.Formatted, u.Profile.GivenName, u.Profile.FamilyName}
		if remove {
			n = nameBody{}
		} else if json.Unmarshal(value, &n) != nil {
			return bad(invalidValue, "name é um objeto, com formatted, givenName e familyName")
		}
		u.Profile.Formatted, u.Profile.GivenName, u.Profile.FamilyName = n.Formatted, n.GivenName, n.FamilyName
		return nil
	case "emails", "emails.value":
		return setEmails(u, remove, original, value)
	case "id", "meta", "groups", "schemas":
		return bad(mutability, "%q é só de leitura", original)
	}
	if slices.Contains(notKept, attribute) || attribute == "name" || attribute == "emails" {
		return nil
	}
	return bad(invalidPath, "o caminho %q não existe numa pessoa", original)
}

// setEmails lê a lista de e-mails, um só ou o texto dele.
func setEmails(u *cp.DirectoryUser, remove bool, path string, value json.RawMessage) error {
	var list []emailBody
	var one emailBody
	var text string
	switch {
	case remove:
	case json.Unmarshal(value, &list) == nil:
		text = primary(list)
	case json.Unmarshal(value, &one) == nil:
		text = one.Value
	case json.Unmarshal(value, &text) != nil:
		return bad(invalidValue, "%q é uma lista de e-mails", path)
	}
	u.Profile.Email = text
	return nil
}
