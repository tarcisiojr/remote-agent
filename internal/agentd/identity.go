package agentd

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	mathrand "math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"remote-agents/internal/protocol"
	"remote-agents/internal/tlsconf"
)

const (
	renewTimeout = 15 * time.Second
	// identityPatience é quanto a partida espera pela primeira renovação.
	identityPatience = 10 * time.Second
)

// Identity é como a sandbox se apresenta à plataforma: um token de vida curta e a
// credencial que o renova. A primeira credencial vem no ambiente do container; as
// seguintes ficam num arquivo do volume da home, para sobreviver à suspensão.
//
// O arquivo é cifrado com a credencial do ambiente, que não está em volume
// nenhum: quem copia a home, como uma troca de sandbox ou um backup, não leva a
// identidade junto.
type Identity struct {
	RelayURL  string
	RelayCA   string
	SandboxID string
	// BootToken é o token do ambiente. Vale até a primeira renovação e, numa
	// plataforma que não renova, é o único.
	BootToken string
	// Credential é a credencial do ambiente; vazia, nada é renovado.
	Credential string
	// Path é o arquivo da credencial atual.
	Path    string
	Log     *slog.Logger
	Backoff Backoff
	// Patience troca identityPatience; zero o mantém.
	Patience time.Duration

	mu      sync.Mutex
	token   string
	current string
	once    sync.Once
	refused chan struct{}
	renewed chan struct{}
	// loop é a renovação em andamento. Quem encerra ctx e precisa da pasta parada
	// espera por ela.
	loop sync.WaitGroup
}

func (i *Identity) init() {
	i.once.Do(func() {
		i.refused, i.renewed = make(chan struct{}, 1), make(chan struct{}, 1)
		i.token, i.current = i.BootToken, i.Credential
		saved, err := i.load()
		switch {
		case err == nil:
			i.current = saved
		case !errors.Is(err, os.ErrNotExist) && i.Credential != "":
			// De outro container, como na home que veio de outra sandbox.
			i.Log.Info("credencial guardada não é deste ambiente; usando a dele", "motivo", err)
		}
	})
}

// Token é o token que vale agora.
func (i *Identity) Token() string {
	i.init()
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.token
}

// Renewed avisa que o token mudou.
func (i *Identity) Renewed() <-chan struct{} {
	i.init()
	return i.renewed
}

// Refused diz que a plataforma recusou o token: a renovação não espera a hora.
func (i *Identity) Refused() {
	i.init()
	select {
	case i.refused <- struct{}{}:
	default:
	}
}

// Start busca o primeiro token e o mantém novo até ctx acabar. Volta quando ele
// chega ou quando não dá mais para esperar: a sandbox sobe mesmo sem plataforma.
func (i *Identity) Start(ctx context.Context) {
	i.init()
	if i.Credential == "" {
		return
	}
	ready := make(chan struct{})
	i.loop.Go(func() { i.keep(ctx, sync.OnceFunc(func() { close(ready) })) })
	patience := i.Patience
	if patience == 0 {
		patience = identityPatience
	}
	select {
	case <-ready:
	case <-ctx.Done():
	case <-time.After(patience):
		i.Log.Warn("a plataforma ainda não renovou o acesso; a sandbox segue tentando")
	}
}

func (i *Identity) keep(ctx context.Context, ready func()) {
	for ctx.Err() == nil {
		ttl, err := i.renew(ctx)
		var wait time.Duration
		if err != nil {
			wait = spread(i.Backoff.Next())
			if ctx.Err() == nil {
				i.Log.Warn("acesso não renovado; tentando de novo", "erro", err, "espera", wait)
			}
		} else {
			i.Backoff.Reset()
			ready()
			// Entre a metade e três quartos do prazo: sobra tempo para insistir, e
			// as sandboxes não renovam todas juntas.
			wait = ttl/2 + time.Duration(mathrand.Int64N(int64(ttl/4)+1))
		}
		// Depois de um erro, uma recusa não apressa a espera.
		hurry := i.refused
		if err != nil {
			hurry = nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		case <-hurry:
		}
	}
}

// spread sorteia uma espera entre a metade de d e d.
func spread(d time.Duration) time.Duration {
	return d/2 + time.Duration(mathrand.Int64N(int64(d/2)+1))
}

// renew troca a credencial. A nova só é usada depois de gravada: se a sandbox cai
// em qualquer ponto, a que está no disco ainda vale. Sem conseguir gravar, ela
// segue com a de antes, que a plataforma aceita enquanto a nova não for usada.
func (i *Identity) renew(ctx context.Context) (time.Duration, error) {
	reply, err := i.exchange(ctx)
	if err != nil {
		return 0, err
	}
	if err := i.save(reply.Credential); err != nil {
		i.Log.Warn("a credencial nova não foi guardada; a anterior continua em uso", "erro", err)
	} else {
		i.current = reply.Credential
	}
	i.mu.Lock()
	i.token = reply.Token
	i.mu.Unlock()
	select { // recusas de antes são do token antigo
	case <-i.refused:
	default:
	}
	select {
	case i.renewed <- struct{}{}:
	default:
	}
	return time.Duration(reply.ExpiresIn) * time.Second, nil
}

func (i *Identity) exchange(ctx context.Context) (protocol.RenewReply, error) {
	ctx, cancel := context.WithTimeout(ctx, renewTimeout)
	defer cancel()
	u, err := relayHTTPURL(i.RelayURL)
	if err != nil {
		return protocol.RenewReply{}, err
	}
	body, _ := json.Marshal(protocol.RenewRequest{Credential: i.current}) // só texto: não falha
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.JoinPath(protocol.AgentRenewPath).String(), bytes.NewReader(body))
	if err != nil {
		return protocol.RenewReply{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	transport, err := tlsconf.Transport(i.RelayCA)
	if err != nil {
		return protocol.RenewReply{}, err
	}
	defer transport.CloseIdleConnections()
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		return protocol.RenewReply{}, fmt.Errorf("falando com a plataforma: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return protocol.RenewReply{}, fmt.Errorf("a plataforma respondeu %d à renovação", resp.StatusCode)
	}
	var reply protocol.RenewReply
	err = json.NewDecoder(io.LimitReader(resp.Body, protocol.MaxRenewBody)).Decode(&reply)
	if err != nil || reply.Token == "" || reply.Credential == "" || reply.ExpiresIn <= 0 {
		return protocol.RenewReply{}, errors.New("a resposta da renovação veio incompleta")
	}
	return reply, nil
}

// seal é a cifra do arquivo, com a chave tirada da credencial do ambiente.
func (i *Identity) seal() (cipher.AEAD, error) {
	key := sha256.Sum256([]byte("remote-agents credential file\n" + i.Credential))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (i *Identity) load() (string, error) {
	data, err := readSaved(i.Path)
	if err != nil {
		return "", err
	}
	aead, err := i.seal()
	if err != nil {
		return "", err
	}
	plain, err := aead.Open(nil, nil, data, []byte(i.SandboxID))
	return string(plain), err
}

// save grava a credencial e só volta com ela no disco.
func (i *Identity) save(credential string) error {
	aead, err := i.seal()
	if err != nil {
		return err
	}
	dir := filepath.Dir(i.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	next, err := os.CreateTemp(dir, ".nova-*") // nasce 0600
	if err != nil {
		return err
	}
	_, err = next.Write(aead.Seal(nil, nil, []byte(credential), []byte(i.SandboxID)))
	err = errors.Join(err, next.Sync(), next.Close())
	if err == nil {
		err = os.Rename(next.Name(), i.Path)
	}
	if err != nil {
		_ = os.Remove(next.Name())
		return err
	}
	folder, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(folder.Sync(), folder.Close())
}
