package blueprints_test

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

func flaw(id, severity, fixed string) provider.Vulnerability {
	return provider.Vulnerability{ID: id, Package: "openssl", Version: "1", Fixed: fixed, Severity: severity}
}

// fixSetup liga a atualização por correção, com a regra de imagens from. O que o
// verificador acha em cada imagem sai de found, pelo digest dela.
func fixSetup(t *testing.T, from cp.Severity, onFix bool) (e *upkeepEnv, found func(version int, list ...provider.Vulnerability), scan func()) {
	t.Helper()
	e = refreshSetup(t, func(r *blueprints.UpkeepRequest) { r.OnFix, r.Cron = onFix, "0 3 28 * *" })
	found, scan = scanned(t, e, from)
	return e, found, scan
}

// scanned faz o verificador achar em cada imagem de e o que found disser.
func scanned(t *testing.T, e *upkeepEnv, from cp.Severity) (found func(version int, list ...provider.Vulnerability), scan func()) {
	t.Helper()
	org, _ := e.Store.Organization(t.Context())
	org.Policy.Blueprints = cp.BlueprintRules{BlockFrom: &from}
	if err := e.Store.SetOrganization(t.Context(), org); err != nil {
		t.Fatal(err)
	}
	flaws := map[string][]provider.Vulnerability{}
	e.Builder.Scan = func(ref string) ([]provider.Vulnerability, error) {
		for digest, list := range flaws {
			if strings.Contains(ref, digest) {
				return list, nil
			}
		}
		return nil, nil
	}
	e.Builder.DBAt = func() (time.Time, error) { return time.Now(), nil }
	versions := func() []cp.BlueprintVersion {
		list, err := e.Store.ListBlueprintVersions(t.Context(), e.id)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	found = func(version int, list ...provider.Vulnerability) {
		for _, v := range versions() {
			if v.Version == version {
				flaws[cptest.DigestOf(v.Image)] = list
			}
		}
	}
	scan = func() {
		t.Helper()
		b := e.detail(t).Blueprint // sem o pedido, ela só é verificada de novo em uma semana
		if err := e.Images.Request(t.Context(), b.ImageUse()); err != nil && !errors.Is(err, cp.ErrConflict) {
			t.Fatal(err)
		}
		if err := errors.Join(e.Images.UpdateDB(t.Context()), e.Images.ScanDue(t.Context())); err != nil {
			t.Fatal(err)
		}
	}
	scan() // a primeira verificação não acha nada
	return found, scan
}

func TestUmaCorrecaoNovaRefazAImagem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, found, scan := fixSetup(t, cp.SeverityNever, true)
		if e.pass(t, 2); e.detail(t).LatestVersion != 1 {
			t.Fatal("sem falha, nada a refazer")
		}
		found(1, flaw("CVE-1", "CRITICAL", "2"))
		time.Sleep(26 * time.Hour)
		scan()
		e.pass(t, 5)
		run := e.last(t)
		if e.detail(t).Version != 2 || run.Reason != cp.RunByFix || run.State != cp.RunDone || run.Kind != cp.RunImage {
			t.Fatalf("refeita: %+v", run)
		}

		// Outra falha, dias depois: no máximo uma vez por semana.
		scan()
		found(2, flaw("CVE-2", "CRITICAL", "2"))
		time.Sleep(26 * time.Hour)
		scan()
		if e.pass(t, 3); e.detail(t).LatestVersion != 2 {
			t.Fatal("cedo demais para outra")
		}
	})
}

func TestACorrecaoQueNaoVeioAvisaUmaVez(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, found, scan := fixSetup(t, cp.SeverityNever, true)
		pinned := flaw("CVE-1", "CRITICAL", "2")
		found(1, pinned)
		time.Sleep(26 * time.Hour)
		scan()
		e.pass(t, 5)
		found(2, pinned) // o Dockerfile a fixa
		scan()
		e.pass(t, 3)
		run := e.last(t)
		if run.State != cp.RunSkipped || !strings.Contains(run.Error, "CVE-1 em openssl continua") || len(e.told) != 1 || !strings.Contains(e.told[0], "O Dockerfile precisa mudar") {
			t.Fatalf("%+v %q", run, e.told)
		}
		time.Sleep(26 * time.Hour)
		if e.pass(t, 3); len(e.told) != 1 || e.detail(t).LatestVersion != 2 {
			t.Fatalf("não insiste: %q", e.told)
		}
	})
}

func TestOQueNaoPedeAtualizacao(t *testing.T) {
	for name, c := range map[string]struct {
		from  cp.Severity
		onFix bool
		flaw  provider.Vulnerability
		want  int
	}{
		"desligada":            {cp.SeverityNever, false, flaw("CVE-1", "CRITICAL", "2"), 1},
		"sem correção":         {cp.SeverityNever, true, flaw("CVE-1", "CRITICAL", ""), 1},
		"alta, só avisando":    {cp.SeverityNever, true, flaw("CVE-1", "HIGH", "2"), 1},
		"alta, com a regra":    {cp.SeverityHigh, true, flaw("CVE-1", "HIGH", "2"), 2},
		"média, abaixo dela":   {cp.SeverityHigh, true, flaw("CVE-1", "MEDIUM", "2"), 1},
		"crítica, só avisando": {cp.SeverityNever, true, flaw("CVE-1", "CRITICAL", "2"), 2},
	} {
		t.Run(name, bubble(func(t *testing.T) {
			e, found, scan := fixSetup(t, c.from, c.onFix)
			found(1, c.flaw)
			time.Sleep(26 * time.Hour)
			scan()
			if e.pass(t, 5); e.detail(t).LatestVersion != c.want {
				t.Fatalf("versão %d: %+v", e.detail(t).LatestVersion, e.stored(t))
			}
		}))
	}
}

func TestCorrecaoComOBancoForaDoAr(t *testing.T) {
	for _, method := range []string{"ListBlueprints", "ListBlueprintVersions", "ListRuns", "Organization"} {
		t.Run(method, bubble(func(t *testing.T) {
			e, found, scan := fixSetup(t, cp.SeverityNever, true)
			found(1, flaw("CVE-1", "CRITICAL", "2"))
			time.Sleep(26 * time.Hour)
			scan()
			e.db.Fail(method)
			if _, err := e.Blueprints.Round(t.Context()); !errors.Is(err, storetest.ErrInjected) {
				t.Fatalf("a falha precisa aparecer: %v", err)
			}
			e.db.Fail()
			if e.pass(t, 5); e.detail(t).Version != 2 {
				t.Fatalf("depois ela acontece: %+v", e.last(t))
			}
		}))
	}
}

func TestAvisoDaCorrecaoComOBancoForaDoAr(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, found, scan := fixSetup(t, cp.SeverityNever, true)
		pinned := flaw("CVE-1", "CRITICAL", "2")
		found(1, pinned)
		time.Sleep(26 * time.Hour)
		scan()
		e.pass(t, 5)
		found(2, pinned)
		scan()
		for _, method := range []string{"StartRun", "FinishRun"} {
			e.db.Fail(method)
			if _, err := e.Blueprints.Round(t.Context()); !errors.Is(err, storetest.ErrInjected) || len(e.told) != 0 {
				t.Fatalf("%s: %v %q", method, err, e.told)
			}
		}
	})
}
