// Package tlsconf monta o TLS entre as sandboxes, o Relay e o control plane.
package tlsconf

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"
)

// Transport devolve um transporte HTTP que confia só na CA informada (PEM).
// Com caPEM vazio vale a lista de CAs do sistema.
func Transport(caPEM string) (*http.Transport, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if caPEM == "" {
		return tr, nil
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(caPEM)) {
		return nil, errors.New("a CA do Relay não tem certificados PEM válidos")
	}
	tr.TLSClientConfig.RootCAs = pool
	return tr, nil
}

// keyPair relê o certificado quando o arquivo muda, para a renovação (ex.: do
// cert-manager) valer sem reiniciar o serviço e derrubar os terminais.
type keyPair struct {
	certFile, keyFile string

	mu      sync.Mutex
	cert    *tls.Certificate
	modTime time.Time
}

func (k *keyPair) load() (*tls.Certificate, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	info, err := os.Stat(k.certFile)
	if err == nil && k.cert != nil && info.ModTime().Equal(k.modTime) {
		return k.cert, nil
	}
	if err == nil {
		var cert tls.Certificate
		if cert, err = tls.LoadX509KeyPair(k.certFile, k.keyFile); err == nil {
			k.cert, k.modTime = &cert, info.ModTime()
			return k.cert, nil
		}
	}
	if k.cert != nil {
		// Troca pela metade (só um dos arquivos novo): segue com o anterior.
		return k.cert, nil
	}
	return nil, fmt.Errorf("carregando o certificado TLS: %w", err)
}

// Server devolve a configuração de um servidor com o certificado dos arquivos.
func Server(certFile, keyFile string) (*tls.Config, error) {
	pair := &keyPair{certFile: certFile, keyFile: keyFile}
	if _, err := pair.load(); err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return pair.load() },
	}, nil
}
