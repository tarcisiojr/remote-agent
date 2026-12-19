package tlsconf

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writePair grava um certificado autoassinado para 127.0.0.1 e devolve o PEM.
func writePair(t *testing.T, certFile, keyFile string, serial int64, modTime time.Time) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "relay"}, NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalPKCS8PrivateKey(key)
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	for file, data := range map[string][]byte{certFile: cert, keyFile: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})} {
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, modTime, modTime); err != nil {
			t.Fatal(err)
		}
	}
	return string(cert)
}

func get(t *testing.T, url, ca string) (int64, error) {
	t.Helper()
	tr, err := Transport(ca)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.CloseIdleConnections()
	resp, err := (&http.Client{Transport: tr}).Get(url)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.TLS.PeerCertificates[0].SerialNumber.Int64(), nil
}

func TestCertificadoRenovadoSemReiniciar(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if _, err := Server(certFile, keyFile); err == nil {
		t.Fatal("sem arquivos o servidor não pode subir")
	}
	start := time.Now().Add(-time.Hour)
	ca1 := writePair(t, certFile, keyFile, 1, start)
	cfg, err := Server(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	// Servidor próprio: o httptest responde com o certificado dele quando o
	// cliente conecta por IP.
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.NotFoundHandler(), ErrorLog: log.New(io.Discard, "", 0), ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	url := "https://" + ln.Addr().String()

	if serial, err := get(t, url, ca1); err != nil || serial != 1 {
		t.Fatalf("primeiro certificado: %d %v", serial, err)
	}
	if _, err := get(t, url, ""); err == nil {
		t.Fatal("as CAs do sistema não podem aceitar a CA interna")
	}

	// Arquivo pela metade: continua com o certificado anterior.
	if err := os.WriteFile(certFile, []byte("incompleto"), 0o600); err != nil {
		t.Fatal(err)
	}
	if serial, err := get(t, url, ca1); err != nil || serial != 1 {
		t.Fatalf("durante a troca: %d %v", serial, err)
	}
	ca2 := writePair(t, certFile, keyFile, 2, start.Add(time.Minute))
	if serial, err := get(t, url, ca2); err != nil || serial != 2 {
		t.Fatalf("depois da troca: %d %v", serial, err)
	}
	if _, err := get(t, url, ca1); err == nil {
		t.Fatal("a CA antiga não deveria valer para o certificado novo")
	}
}

func TestCAInvalida(t *testing.T) {
	if _, err := Transport("isto não é PEM"); err == nil {
		t.Fatal("esperava erro")
	}
}
