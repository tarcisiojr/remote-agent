#!/bin/sh
# Publica a VM de teste em HTTPS, com login de verdade e cofre de segredos.
# Roda como root, na raiz do código, depois do install.sh; pode repetir.
# Uso: public.sh <endereço, ex.: 203-0-113-9.sslip.io>
set -eu
HOST="${1:?uso: public.sh <endereço>}"
case "$HOST" in *[!a-z0-9.-]*) echo "endereço inválido: $HOST" >&2; exit 1 ;; esac
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
STATE=/var/lib/remote-agents
DIR="$(mktemp -d)"
trap 'rm -rf "$DIR"' EXIT
umask 077
install -d -m 0700 "$STATE"
apply() { kubectl apply -f - >/dev/null; }
field() { kubectl -n "$1" get secret "$2" -o "jsonpath={.data.$3}" | base64 -d; }

# --- segredos, gerados uma vez só: trocar a chave do cofre perderia os dados
if ! kubectl -n ra-data get secret openbao >/dev/null 2>&1; then
  openssl rand -hex 32 | tr -d '\n' > "$DIR/token"
  openssl rand -hex 32 | tr -d '\n' > "$DIR/seal"
  kubectl -n ra-data create secret generic openbao --from-file OPENBAO_TOKEN="$DIR/token" --from-file OPENBAO_SEAL_KEY="$DIR/seal" >/dev/null
fi
if ! kubectl -n ra-data get secret keycloak-realm >/dev/null 2>&1; then
  openssl rand -hex 32 | tr -d '\n' > "$DIR/client"
  openssl rand -base64 18 | tr -d '\n' > "$STATE/senha-inicial"
  python3 -I - "$HOST" "$DIR/client" "$STATE/senha-inicial" > "$DIR/realm.json" <<'P'
import json, sys
host, client_file, password_file = sys.argv[1:]
realm = json.load(open("deploy/compose/keycloak/realm.json"))
client = realm["clients"][0]
client["secret"] = open(client_file).read()
client["redirectUris"] = [f"https://{host}/api/auth/callback"]
client["attributes"]["post.logout.redirect.uris"] = f"https://{host}/*"
# Uma pessoa só; ela troca a senha no primeiro acesso.
user = {**realm["users"][0], "username": "ra-admin", "email": "ra-admin@localhost.test", "firstName": "Administração", "lastName": "VM"}
user["credentials"] = [{"type": "password", "value": open(password_file).read(), "temporary": True}]
user["requiredActions"] = ["UPDATE_PASSWORD"]  # a importação ignora "temporary"
realm.update(displayName="Remote Agents", sslRequired="external", users=[user], bruteForceProtected=True,
             failureFactor=10, passwordPolicy="length(12) and notUsername")
json.dump(realm, sys.stdout)
P
  kubectl -n ra-data create secret generic keycloak-realm --from-file realm.json="$DIR/realm.json" \
    --from-file client="$DIR/client" >/dev/null
fi
field ra-data keycloak-realm client > "$DIR/client"
field ra-data openbao OPENBAO_TOKEN > "$DIR/token"
kubectl -n ra-control create secret generic remote-agents-patch --from-file OIDC_CLIENT_SECRET="$DIR/client" \
  --from-file OPENBAO_TOKEN="$DIR/token" --dry-run=client -o json | python3 -I -c 'import json,sys; print(json.dumps({"data": json.load(sys.stdin)["data"]}))' > "$DIR/patch"
kubectl -n ra-control patch secret remote-agents --patch-file "$DIR/patch" >/dev/null

# --- login e cofre
kubectl -n ra-data create configmap openbao --from-file deploy/compose/openbao/openbao.hcl --dry-run=client -o yaml | apply
kubectl -n ra-data create configmap keycloak --from-literal KC_HOSTNAME="https://$HOST/auth" --dry-run=client -o yaml | apply
kubectl apply -f deploy/vm/public.yaml >/dev/null
kubectl -n ra-data rollout status deploy/openbao --timeout 180s
kubectl -n ra-data rollout status deploy/keycloak --timeout 300s

# --- plataforma: o install.sh lê este arquivo e mantém a configuração
cat > "$STATE/values.yaml" <<V
publicURL: https://$HOST
auth: { mode: oidc, secureCookies: true }
oidc:
  issuerURL: https://$HOST/auth/realms/remote-agents
  discoveryURL: http://keycloak.ra-data:8080/auth/realms/remote-agents
openbaoURL: http://openbao.ra-data:8200
V
helm upgrade remote-agents deploy/helm/remote-agents -n ra-control --reuse-values -f "$STATE/values.yaml" --wait --timeout 5m >/dev/null
# Os segredos entram como variáveis: só um pod novo enxerga os que mudaram.
kubectl -n ra-control rollout restart deploy/controlplane >/dev/null
kubectl -n ra-control rollout status deploy/controlplane --timeout 180s

# --- HTTPS: só a interface e as páginas de login; o console do Keycloak não sai
command -v caddy >/dev/null || { apt-get update -qq; DEBIAN_FRONTEND=noninteractive apt-get install -y -qq caddy >/dev/null; }
ip() { kubectl -n "$1" get svc "$2" -o 'jsonpath={.spec.clusterIP}'; }
cat > "$DIR/Caddyfile" <<C
{
	auto_https disable_redirects
}
$HOST {
	header Strict-Transport-Security "max-age=86400"
	@login path /auth/realms/remote-agents/* /auth/resources/*
	handle @login {
		reverse_proxy $(ip ra-data keycloak):8080
	}
	handle /auth/* {
		respond 404
	}
	handle {
		reverse_proxy $(ip ra-control web):80
	}
}
C
install -m 0644 "$DIR/Caddyfile" /etc/caddy/Caddyfile
systemctl enable caddy >/dev/null 2>&1
systemctl restart caddy
echo "publicada em https://$HOST (usuário ra-admin; senha inicial em $STATE/senha-inicial)"
