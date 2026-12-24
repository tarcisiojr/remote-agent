package provider

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"remote-agents/internal/protocol"
)

const oneLogin = `[{"agent":"claude","account":"org-a"}]`

var wantLogin = []protocol.SavedLogin{{Agent: "claude", Account: "org-a"}}

func TestDockerLeEApagaOsLoginsPorFora(t *testing.T) {
	ctx := context.Background()
	d, fake := setup(t)
	fake.output = oneLogin
	got, err := d.SavedLogins(ctx, "img", "ra-home-ana")
	if err != nil || !reflect.DeepEqual(got, wantLogin) {
		t.Fatalf("%+v %v", got, err)
	}
	body := fake.bodies["POST /containers/create"]
	host := body["HostConfig"].(map[string]any)
	mounts := host["Mounts"].([]any)
	if from := mounts[0].(map[string]any); len(mounts) != 1 || host["Binds"] != nil || from["Source"] != "ra-home-ana" || from["Target"] != "/from" || from["ReadOnly"] != true || host["NetworkMode"] != "none" || !fake.has("DELETE /containers/c1") {
		t.Fatalf("só leitura, sem rede, e sai: %v %v", host, fake.calls)
	}
	if err := d.EraseLogin(ctx, "img", "ra-home-ana", wantLogin[0]); err != nil {
		t.Fatal(err)
	}
	fake.output = "nada disso"
	if _, err := d.SavedLogins(ctx, "img", "ra-home-ana"); err == nil {
		t.Error("uma saída que não se entende é uma falha, e não a falta de login")
	}
	fake.output, fake.exitCode = oneLogin, 1
	if _, err := d.SavedLogins(ctx, "img", "ra-home-ana"); err == nil {
		t.Error("a leitura falhou")
	}
	if err := d.EraseLogin(ctx, "img", "ra-home-ana", wantLogin[0]); err == nil {
		t.Error("a limpeza falhou")
	}
	fake.failPath = "POST /containers/create"
	if _, err := d.SavedLogins(ctx, "img", "ra-home-ana"); err == nil {
		t.Error("sem container, não há leitura")
	}
	fake.lost["ra-home-bia"] = true
	if got, err := d.SavedLogins(ctx, "img", "ra-home-bia"); err != nil || got != nil {
		t.Errorf("quem nunca abriu uma sandbox: %v %v", got, err)
	}
	if err := d.EraseLogin(ctx, "img", "ra-home-bia", wantLogin[0]); err != nil {
		t.Errorf("nada a apagar: %v", err)
	}
}

func TestKubernetesLeEApagaOsLoginsPorFora(t *testing.T) {
	ctx := context.Background()
	k, fake := setupKube(t)
	if got, err := k.SavedLogins(ctx, "img", "ra-home-ana"); err != nil || got != nil {
		t.Errorf("quem nunca abriu uma sandbox: %v %v", got, err)
	}
	if err := k.EraseLogin(ctx, "img", "ra-home-ana", wantLogin[0]); err != nil {
		t.Errorf("nada a apagar: %v", err)
	}
	fake.objects["persistentvolumeclaims/ra-home-ana"] = map[string]any{}
	fake.message = oneLogin
	if got, err := k.SavedLogins(ctx, "img", "ra-home-ana"); err != nil || !reflect.DeepEqual(got, wantLogin) {
		t.Fatalf("%+v %v", got, err)
	}
	if err := k.EraseLogin(ctx, "img", "ra-home-ana", wantLogin[0]); err != nil {
		t.Fatal(err)
	}
	fake.exitCode = 1
	if _, err := k.SavedLogins(ctx, "img", "ra-home-ana"); err == nil {
		t.Error("a leitura falhou")
	}
	if err := k.EraseLogin(ctx, "img", "ra-home-ana", wantLogin[0]); err == nil {
		t.Error("a limpeza falhou")
	}
	fake.failCall = "POST pods"
	if _, err := k.SavedLogins(ctx, "img", "ra-home-ana"); err == nil {
		t.Error("sem pod, não há leitura")
	}
}

func TestApagarDizSeOLoginJaEDeOutraConta(t *testing.T) {
	ctx := context.Background()
	d, docker := setup(t)
	docker.exitCode = protocol.OtherLoginExit
	if err := d.EraseLogin(ctx, "img", "ra-home-ana", wantLogin[0]); !errors.Is(err, ErrOtherLogin) {
		t.Errorf("no Docker: %v", err)
	}
	k, kube := setupKube(t)
	kube.objects["persistentvolumeclaims/ra-home-ana"] = map[string]any{}
	kube.exitCode = protocol.OtherLoginExit
	if err := k.EraseLogin(ctx, "img", "ra-home-ana", wantLogin[0]); !errors.Is(err, ErrOtherLogin) {
		t.Errorf("no Kubernetes: %v", err)
	}
	kube.exitCode = protocol.LoginNotOwnedExit
	if err := k.EraseLogin(ctx, "img", "ra-home-ana", wantLogin[0]); !errors.Is(err, ErrLoginNotOwned) {
		t.Errorf("de outro usuário do sistema: %v", err)
	}
	if got := eraseLoginScript(protocol.SavedLogin{Agent: "claude", Account: "a'; rm -rf /to"}); got != `exec `+agentdPath+` erase-login /to 'claude' 'a'\''; rm -rf /to'` {
		t.Errorf("a conta é um argumento só: %s", got)
	}
}
