package provider

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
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
	if err := d.EraseLogin(ctx, "img", "ra-home-ana", "claude/x"); err != nil {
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
	if err := d.EraseLogin(ctx, "img", "ra-home-ana", "claude/x"); err == nil {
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
	if err := d.EraseLogin(ctx, "img", "ra-home-bia", "claude/x"); err != nil {
		t.Errorf("nada a apagar: %v", err)
	}
}

func TestKubernetesLeEApagaOsLoginsPorFora(t *testing.T) {
	ctx := context.Background()
	k, fake := setupKube(t)
	if got, err := k.SavedLogins(ctx, "img", "ra-home-ana"); err != nil || got != nil {
		t.Errorf("quem nunca abriu uma sandbox: %v %v", got, err)
	}
	if err := k.EraseLogin(ctx, "img", "ra-home-ana", "claude/x"); err != nil {
		t.Errorf("nada a apagar: %v", err)
	}
	fake.objects["persistentvolumeclaims/ra-home-ana"] = map[string]any{}
	fake.message = oneLogin
	if got, err := k.SavedLogins(ctx, "img", "ra-home-ana"); err != nil || !reflect.DeepEqual(got, wantLogin) {
		t.Fatalf("%+v %v", got, err)
	}
	if err := k.EraseLogin(ctx, "img", "ra-home-ana", "claude/x"); err != nil {
		t.Fatal(err)
	}
	fake.exitCode = 1
	if _, err := k.SavedLogins(ctx, "img", "ra-home-ana"); err == nil {
		t.Error("a leitura falhou")
	}
	if err := k.EraseLogin(ctx, "img", "ra-home-ana", "claude/x"); err == nil {
		t.Error("a limpeza falhou")
	}
	fake.failCall = "POST pods"
	if _, err := k.SavedLogins(ctx, "img", "ra-home-ana"); err == nil {
		t.Error("sem pod, não há leitura")
	}
}

// A limpeza roda sobre uma pasta em que qualquer sandbox da pessoa escreve.
func TestApagarOLoginNaoSegueLinks(t *testing.T) {
	run := func(root, file string) {
		t.Helper()
		script := strings.ReplaceAll(eraseLoginScript(file), "/to/", root+"/")
		if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", script, err, out)
		}
	}
	exists := func(path string) bool { _, err := os.Lstat(path); return err == nil }
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	write(root + "/claude/login")
	write(root + "/claude/outro")
	run(root, "claude/login")
	if exists(root+"/claude/login") || !exists(root+"/claude/outro") {
		t.Error("só o login sai")
	}
	run(root, "claude/login") // de novo, sem nada

	elsewhere := t.TempDir()
	write(elsewhere + "/login")
	root = t.TempDir()
	if err := os.Symlink(elsewhere, root+"/claude"); err != nil {
		t.Fatal(err)
	}
	run(root, "claude/login")
	if !exists(elsewhere+"/login") || exists(root+"/claude") {
		t.Error("sai o link, e não o que está do outro lado")
	}
	write(root + "/solto")
	run(root, "solto")
	if exists(root + "/solto") {
		t.Error("um login fora de pasta também sai")
	}
}
