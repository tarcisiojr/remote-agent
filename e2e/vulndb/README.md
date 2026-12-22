# Base de falhas dos testes

`trivy.db.gz` é uma base do Trivy com duas falhas inventadas, para verificar imagens
sem internet e com resultado sempre igual:

| Falha | Pacote | Onde aparece |
|---|---|---|
| CVE-2099-0001, crítica, corrigida em 99.0 | `tmux` do Debian 12 | na imagem base das sandboxes |
| CVE-2099-0002, crítica, corrigida em 4.17.12 | `lodash` do npm | na imagem que tiver um `node_modules/lodash/package.json` antigo |

Ela não tem `metadata.json`: quem a usa grava um com a data do dia (`Version` 2,
`NextUpdate`, `UpdatedAt` e `DownloadedAt`), porque uma base com mais de 7 dias não vale.

Para gerar de novo, num módulo à parte (o bbolt não é dependência da plataforma):

```bash
mkdir /tmp/vulndb && cd /tmp/vulndb && go mod init vulndb
# grave o programa abaixo em main.go
go get go.etcd.io/bbolt && go run . && gzip -9n db/trivy.db
```

```go
package main

import (
	bolt "go.etcd.io/bbolt"
	"os"
)

func main() {
	os.MkdirAll("db", 0o755)
	os.Remove("db/trivy.db")
	d, err := bolt.Open("db/trivy.db", 0o644, &bolt.Options{PageSize: 4096})
	if err != nil {
		panic(err)
	}
	err = d.Update(func(tx *bolt.Tx) error {
		put := func(v string, path ...string) error {
			b, err := tx.CreateBucketIfNotExists([]byte(path[0]))
			if err != nil {
				return err
			}
			for _, p := range path[1 : len(path)-1] {
				if b, err = b.CreateBucketIfNotExists([]byte(p)); err != nil {
					return err
				}
			}
			return b.Put([]byte(path[len(path)-1]), []byte(v))
		}
		for _, e := range []error{
			put(`{"PatchedVersions":["4.17.12"],"VulnerableVersions":["<4.17.12"]}`, "npm::Teste", "lodash", "CVE-2099-0002"),
			put(`{"FixedVersion":"99.0"}`, "debian 12", "tmux", "CVE-2099-0001"),
			put(`{"Title":"Falha de teste na base","Severity":"CRITICAL"}`, "vulnerability", "CVE-2099-0001"),
			put(`{"ID":"teste","Name":"Teste","URL":"https://example.com"}`, "data-source", "npm::Teste"),
			put(`{"Title":"Falha de teste no lodash","Severity":"CRITICAL"}`, "vulnerability", "CVE-2099-0002"),
		} {
			if e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		panic(err)
	}
	d.Close()
}
```
