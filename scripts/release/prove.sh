#!/bin/sh
# Empacota o chart com os digests, confere o resultado e ensaia a publicação num
# registry descartável, com o mesmo publish.sh. Uso: prove.sh PASTA VERSÃO
set -eu
dir="$1" version="$2"
here="$(dirname "$0")"
tmp="$(mktemp -d)"
registry=
cleanup() {
  [ -z "$registry" ] || docker rm -fv "$registry" >/dev/null
  rm -rf "$tmp"
}
trap cleanup EXIT
fail() { echo "prove: $1" >&2; exit 1; }

# --- o chart que a pessoa instala
render() {
  helm template remote-agents "$1" -n ra-control --set publicURL=https://agents.example.com \
    --set existingSecret=remote-agents --set relay.tlsSecret=relay-tls --set openbaoURL=https://openbao.example.com \
    --set oidc.issuerURL=https://sso.example.com/realms/acme --set sandboxes.runtimeClass=kata --set sandboxes.docker.enabled=true
}
helm lint --quiet "$dir/chart-source"
helm package "$dir/chart-source" --version "$version" --app-version "$version" -d "$tmp" >/dev/null
package="$tmp/remote-agents-$version.tgz"
render "$package" > "$tmp/rendered.yaml"
for image in $(python3 "$here/release.py" images); do
  digest="$(python3 "$here/release.py" digest "$dir/$image")"
  grep -q "/remote-agents/$image:$version@$digest" "$tmp/rendered.yaml" || fail "o chart não usa $image por digest"
done

# --- ida e volta num registry descartável
registry="$(docker run -d --label remote-agents.release-prove -p 127.0.0.1::5000 "$(sh "$here/tool.sh" registry)")"
address="$(docker port "$registry" 5000/tcp | head -1)"
curl -sf --retry 30 --retry-delay 1 --retry-all-errors -o /dev/null "http://$address/v2/"
helm push "$package" "oci://$address/staging" --plain-http
rm -rf "$dir/chart"
oras cp --from-plain-http --no-tty "$address/staging/remote-agents:$version" --to-oci-layout "$dir/chart"

sh "$here/publish.sh" "$dir" "$version" "$address/acme"
sh "$here/publish.sh" "$dir" "$version" "$address/acme" >/dev/null || fail "repetir a publicação deveria funcionar"
mkdir "$tmp/pulled"
helm pull "oci://$address/acme/charts/remote-agents" --version "$version" --plain-http -d "$tmp/pulled"
cmp "$package" "$tmp/pulled/remote-agents-$version.tgz" || fail "o chart voltou diferente"
for image in $(python3 "$here/release.py" images); do
  oras cp --from-plain-http --no-tty "$address/acme/remote-agents/$image:$version" --to-oci-layout "$tmp/pulled/$image:$version" >/dev/null
  [ "$(oras resolve --oci-layout "$tmp/pulled/$image:$version")" = "$(python3 "$here/release.py" digest "$dir/$image")" ] || fail "$image voltou diferente"
done
echo "ok: chart e imagens de $version foram ao registry e voltaram iguais"
