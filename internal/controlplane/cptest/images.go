package cptest

import (
	"cmp"
	"context"
	"fmt"
	"sync"

	"remote-agents/internal/controlplane/scm"
)

// FakeImages é a parte de um servidor de código que recebe imagens.
type FakeImages struct {
	mu sync.Mutex
	// Audience é quem vê o que é enviado; vazio, quem vê o projeto.
	Audience scm.Audience
	// Fails traz o erro de cada método, pelo nome.
	Fails map[string]error
	// Sent são as imagens recebidas, e Dropped, os endereços apagados.
	Sent    []scm.Image
	Dropped []string
	// OnUpload roda com a imagem já recebida, como algo que muda no meio do envio.
	OnUpload func()
}

// SetImages muda o servidor simulado, ou o lê.
func (f *FakeImages) SetImages(change func(f *FakeImages)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *FakeImages) ImageAudience(context.Context, string, string, string) (scm.Audience, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cmp.Or(f.Audience, scm.AudienceProject), f.Fails["ImageAudience"]
}

func (f *FakeImages) UploadImage(_ context.Context, _, _, _ string, img scm.Image) (string, error) {
	f.mu.Lock()
	if err := f.Fails["UploadImage"]; err != nil {
		f.mu.Unlock()
		return "", err
	}
	f.Sent = append(f.Sent, img)
	address, then := fmt.Sprintf("/uploads/%032d/%s", len(f.Sent), img.Name), f.OnUpload
	f.mu.Unlock()
	if then != nil {
		then()
	}
	return address, nil
}

func (f *FakeImages) DropImage(_ context.Context, _, _, _, address string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Dropped = append(f.Dropped, address)
	return f.Fails["DropImage"]
}
