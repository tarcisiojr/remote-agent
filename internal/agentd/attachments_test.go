package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

var attachmentBorn = time.Unix(1_767_323_045, 0).UTC()

// bornSessions são sessões nascidas em attachmentBorn.
type bornSessions struct{ *fakeSessions }

func (b bornSessions) List(ctx context.Context) ([]protocol.SessionInfo, error) {
	list, err := b.fakeSessions.List(ctx)
	for i := range list {
		list[i].CreatedAt = attachmentBorn
	}
	return list, err
}

func attachmentsURL(base, session string, born time.Time, id string) string {
	u := base + "/v1/sandboxes/sbx-1/sessions/" + session + "/attachments"
	if id != "" {
		u += "/" + url.PathEscape(id)
	}
	return u + "?born=" + url.QueryEscape(born.Format(time.RFC3339Nano))
}

func get(t *testing.T, url string) (int, http.Header, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, string(data)
}

// O anexo é da sessão em que foi enviado: nem outra sessão, nem outra que teve o mesmo
// nome, nem quem o enviou sem dizer a sessão o misturam.
func TestAnexosDeCadaSessao(t *testing.T) {
	srv, ts := startRelay(t)
	cfg := testConfig(t, ts)
	born := attachmentBorn
	startAgentWith(t, srv, cfg, bornSessions{newFakeSessions("s1", "s2")}, newFakeSpawner())
	content := strings.Repeat("conteúdo do anexo\n", 10_000)
	send := func(name, session string) {
		t.Helper()
		status, body := uploadFile(t, ts.URL+"/v1/sandboxes/sbx-1/uploads?name="+name+"&session="+session, []byte(content))
		if status != http.StatusCreated {
			t.Fatalf("%s: %d %s", name, status, body)
		}
	}
	send("um.txt", "s1")
	send("dois.txt", "s2")
	send("solto.txt", "")
	send("fantasma.txt", "nao-existe")

	status, _, body := get(t, attachmentsURL(ts.URL, "s1", born, ""))
	var got []protocol.Attachment
	if err := json.Unmarshal([]byte(body), &got); err != nil || status != http.StatusOK || len(got) != 1 {
		t.Fatalf("lista: %d %s %v", status, body, err)
	}
	if a := got[0]; a.Name != "um.txt" || a.Size != int64(len(content)) || time.Since(a.At) > time.Hour || a.ID == a.Name {
		t.Errorf("anexo: %+v", a)
	}
	status, header, body := get(t, attachmentsURL(ts.URL, "s1", born, got[0].ID))
	if status != http.StatusOK || body != content || header.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("download: %d, %d bytes, %v", status, len(body), header)
	}
	if status, _, body := get(t, attachmentsURL(ts.URL, "s1", born.Add(time.Hour), "")); status != http.StatusOK || strings.TrimSpace(body) != "[]" {
		t.Errorf("outra sessão de mesmo nome: %d %s", status, body)
	}
	for name, u := range map[string]string{
		"pela outra sessão":       attachmentsURL(ts.URL, "s2", born, got[0].ID),
		"pela de mesmo nome":      attachmentsURL(ts.URL, "s1", born.Add(time.Hour), got[0].ID),
		"um que não existe":       attachmentsURL(ts.URL, "s1", born, "20260102-030405-x.txt"),
		"um nome fora do formato": attachmentsURL(ts.URL, "s1", born, "x.txt"),
	} {
		if status, _, body := get(t, u); status != http.StatusNotFound || !strings.Contains(body, "attachment_not_found") {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
}

// O que está na pasta é de quem manda na sandbox: só sai dela um arquivo comum.
func TestSoSaiArquivoComumDaPastaDaSessao(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "20260102-030405-fora.txt")
	folder := filepath.Join(dir, sessionAttachments("s1", attachmentBorn))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(secret, []byte("segredo"), 0o600))
	must(os.Mkdir(folder, 0o700))
	must(os.WriteFile(filepath.Join(folder, "20260102-030405-bom.txt"), []byte("bom"), 0o600))
	must(os.WriteFile(filepath.Join(folder, "sem-data.txt"), []byte("x"), 0o600))
	must(os.Symlink(secret, filepath.Join(folder, "20260102-030406-link.txt")))
	must(os.Symlink("20260102-030405-bom.txt", filepath.Join(folder, "20260102-030407-dentro.txt")))
	must(os.Mkdir(filepath.Join(folder, "20260102-030408-pasta"), 0o700))
	must(syscall.Mkfifo(filepath.Join(folder, "20260102-030409-fifo"), 0o600))
	big := filepath.Join(folder, "20260102-030410-grande")
	must(os.WriteFile(big, nil, 0o600))
	must(os.Truncate(big, protocol.MaxUploadSize+1))

	list, err := listAttachments(dir, "s1", attachmentBorn)
	if err != nil || len(list) != 1 || list[0].Name != "bom.txt" {
		t.Errorf("lista: %+v %v", list, err)
	}
	entries, _ := os.ReadDir(folder)
	for _, name := range []string{"../20260102-030405-fora.txt", "..", ""} {
		if _, _, err := openAttachment(dir, "s1", attachmentBorn, name); !errors.Is(err, ErrNoAttachment) {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, entry := range entries {
		f, size, err := openAttachment(dir, "s1", attachmentBorn, entry.Name())
		if entry.Name() == "20260102-030405-bom.txt" {
			if err != nil || size != 3 {
				t.Errorf("o bom: %d %v", size, err)
			}
			_ = f.Close()
		} else if !errors.Is(err, ErrNoAttachment) {
			t.Errorf("%s: %v", entry.Name(), err)
		}
	}
	// A pasta da sessão também não pode ser um link para outra.
	must(os.Symlink(folder, filepath.Join(dir, sessionAttachments("s2", attachmentBorn))))
	if list, err := listAttachments(dir, "s2", attachmentBorn); err != nil || len(list) != 0 {
		t.Errorf("pasta que é um link: %+v %v", list, err)
	}
}

func TestListaDeAnexosTemLimite(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, sessionAttachments("s1", attachmentBorn))
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range protocol.MaxAttachments + 5 {
		name := attachmentBorn.Add(time.Duration(i)*time.Second).Format(attachmentStamp) + "-a.txt"
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	list, err := listAttachments(dir, "s1", attachmentBorn)
	newest := attachmentBorn.Add((protocol.MaxAttachments + 4) * time.Second)
	if err != nil || len(list) != protocol.MaxAttachments || !list[0].At.Equal(newest) {
		t.Errorf("%d anexos, o primeiro de %v: %v", len(list), list[0].At, err)
	}
	if list, err := listAttachments(filepath.Join(dir, "nao-existe"), "s1", attachmentBorn); err != nil || len(list) != 0 {
		t.Errorf("sem a pasta: %+v %v", list, err)
	}
	if err := os.Chmod(folder, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
	if _, err := listAttachments(dir, "s1", attachmentBorn); err == nil && os.Getuid() != 0 {
		t.Error("sem poder ler a pasta, deveria falhar")
	}
}

// Entre olhar o arquivo e abri-lo, o agente pode pôr outro no lugar.
func TestArquivoTrocadoNaoSai(t *testing.T) {
	dir := t.TempDir()
	const id = "20260102-030405-nota.txt"
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(id)
	write("outro")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	seen, err := root.Lstat(id)
	if err != nil {
		t.Fatal(err)
	}
	f, _, err := openSeen(root, id, seen)
	if err != nil {
		t.Fatalf("o mesmo arquivo: %v", err)
	}
	_ = f.Close()
	if err := os.Rename(filepath.Join(dir, "outro"), filepath.Join(dir, id)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openSeen(root, id, seen); !errors.Is(err, ErrNoAttachment) {
		t.Errorf("trocado: %v", err)
	}
}

func TestNomeDoAnexoSemCaracteresEscondidos(t *testing.T) {
	if _, name, ok := parseAttachment("20260102-030405-nota\u202efdp\u200b.exe"); !ok || name != "nota\ufffdfdp\ufffd.exe" {
		t.Errorf("%q %t", name, ok)
	}
}
