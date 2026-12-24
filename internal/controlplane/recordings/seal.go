package recordings

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
)

// Este arquivo cifra as gravações. Cada uma tem a própria chave, guardada na linha dela
// cifrada com a da plataforma, que fica no cofre: o banco sozinho não abre nenhuma, e apagar
// a linha leva a chave junto. Cada pedaço está preso à gravação, à pessoa e à ordem dele.

const keySize = 32

// maxOpened é o maior pedaço aberto aceito ao ler.
const maxOpened = 4 << 20

// KeyStore guarda a chave da plataforma no cofre.
type KeyStore interface {
	// RecordingKey devolve a chave; vazia, ainda não há uma.
	RecordingKey(ctx context.Context) ([]byte, error)
	// CreateRecordingKey grava a primeira; false diz que outra partida já a criou.
	CreateRecordingKey(ctx context.Context, key []byte) (bool, error)
}

// platformKey lê a chave da plataforma. create a cria se não há uma: só quem começa uma
// gravação pode, porque uma chave nova não abre as de antes.
func platformKey(ctx context.Context, keys KeyStore, create bool) ([]byte, error) {
	key, err := keys.RecordingKey(ctx)
	if err != nil {
		return nil, err
	}
	if len(key) == 0 && create {
		if _, err := keys.CreateRecordingKey(ctx, randomKey()); err != nil {
			return nil, err
		}
		if key, err = keys.RecordingKey(ctx); err != nil {
			return nil, err
		}
	}
	if len(key) != keySize {
		return nil, errors.New("a chave das gravações não está no cofre")
	}
	return key, nil
}

func randomKey() []byte {
	key := make([]byte, keySize)
	_, _ = rand.Read(key) // não falha
	return key
}

func gcm(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// seal cifra data para o lugar where; open só a abre no mesmo lugar.
func seal(key, data []byte, where string) ([]byte, error) {
	box, err := gcm(key)
	if err != nil {
		return nil, err
	}
	return box.Seal(nil, nil, data, []byte(where)), nil
}

func open(key, data []byte, where string) ([]byte, error) {
	box, err := gcm(key)
	if err != nil {
		return nil, err
	}
	out, err := box.Open(nil, nil, data, []byte(where))
	if err != nil {
		return nil, fmt.Errorf("a gravação não confere com a chave dela: %w", err)
	}
	return out, nil
}

func keyPlace(id, ownerID string) string { return "chave|" + id + "|" + ownerID }

func chunkPlace(id, ownerID string, seq int) string {
	return fmt.Sprintf("pedaço|%s|%s|%d", id, ownerID, seq)
}

// pack comprime e cifra um pedaço.
func pack(key, data []byte, where string) ([]byte, error) {
	var buf bytes.Buffer
	zip := gzip.NewWriter(&buf)
	_, err := zip.Write(data)
	if err = errors.Join(err, zip.Close()); err != nil {
		return nil, err
	}
	return seal(key, buf.Bytes(), where)
}

func unpack(key, data []byte, where string) ([]byte, error) {
	data, err := open(key, data, where)
	if err != nil {
		return nil, err
	}
	zip, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(zip, maxOpened+1))
	if err == nil && len(out) > maxOpened {
		err = errors.New("pedaço de gravação grande demais")
	}
	return out, err
}
