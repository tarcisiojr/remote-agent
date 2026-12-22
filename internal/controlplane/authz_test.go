package controlplane

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
)

// matrix é a tabela de papéis por extenso: quem pode cada ação num recurso da
// Ana. Uma regra nova só passa a valer se também for escrita aqui.
var matrix = map[Action]string{
	ManageAccess: "admin", ManageAgents: "admin", ManageLimits: "admin", ManageNetwork: "admin",
	ManageThemes: "admin", ReadAudit: "admin", UseAnyImage: "admin",

	ViewSandbox: "dona admin", RenameSandbox: "dona admin", SuspendSandbox: "dona admin",
	ResumeSandbox: "dona admin", DeleteSandbox: "dona admin", ReadActivity: "dona admin",
	OpenSandbox: "dona admin", PreviewSandbox: "dona",

	ViewTrigger: "dona", EditTrigger: "dona", DeleteTrigger: "dona admin", RunTrigger: "dona", ReadTriggerSecret: "dona",
	ViewTask: "dona admin",

	ViewBlueprint: "dona", EditBlueprint: "dona admin", DeleteBlueprint: "dona admin",
	ViewMemory: "dona", EditMemory: "dona", DeleteMemory: "dona",
}

// orgActions são as ações que não têm um recurso de alguém.
var orgActions = []Action{ManageAccess, ManageAgents, ManageLimits, ManageNetwork, ManageThemes, ReadAudit, UseAnyImage}

func TestMatrizDePermissoes(t *testing.T) {
	people := map[string]User{
		"dona":    {ID: "ana", Role: RoleDev},
		"colega":  {ID: "bia", Role: RoleDev},
		"admin":   {ID: "ops", Role: RoleAdmin},
		"ninguém": {},
	}
	if got, want := slices.Sorted(maps.Keys(rules)), slices.Sorted(maps.Keys(matrix)); !slices.Equal(got, want) {
		t.Fatalf("ações das regras e da matriz diferem:\n%v\n%v", got, want)
	}
	for action, allowed := range matrix {
		for name, user := range people {
			res := Resource{OwnerID: "ana"}
			if slices.Contains(orgActions, action) {
				res = Organization
			}
			if got, want := Can(user, action, res), slices.Contains(strings.Fields(allowed), name); got != want {
				t.Errorf("%s por %s = %v, esperado %v", action, name, got, want)
			}
		}
	}
}

func TestBlueprintAbertoEDoCatalogo(t *testing.T) {
	dev, admin := User{ID: "bia", Role: RoleDev}, User{ID: "ops", Role: RoleAdmin}
	catalog := Blueprint{Source: BlueprintBuiltin}.Resource()
	if !Can(dev, ViewBlueprint, catalog) || Can(dev, EditBlueprint, catalog) || !Can(admin, EditBlueprint, catalog) {
		t.Error("todos usam o catálogo, e só o administrador o edita")
	}
	private := Blueprint{Source: BlueprintSnapshot, CreatedBy: "ana", Private: true}.Resource()
	if Can(dev, ViewBlueprint, private) || Can(admin, ViewBlueprint, private) {
		t.Error("o blueprint que o agente criou sozinho é só da dona")
	}
}

func TestErroDaRecusa(t *testing.T) {
	dev := User{ID: "bia", Role: RoleDev}
	if err := Authorize(dev, ViewSandbox, Resource{OwnerID: "ana"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("recurso de outra pessoa: %v", err)
	}
	if err := Authorize(dev, ManageLimits, Organization); !errors.Is(err, ErrForbidden) {
		t.Errorf("ação da organização: %v", err)
	}
	if err := Authorize(dev, "sandbox:nova", Resource{OwnerID: "bia"}); err == nil {
		t.Error("ação fora das regras tem de ser negada")
	}
}
