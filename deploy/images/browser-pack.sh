#!/bin/sh
# Junta em /opt/browser o Chromium sem tela já instalado e o que ele precisa para rodar
# numa sandbox qualquer: as bibliotecas, as fontes e a lista dos pacotes de onde vieram.
set -eu
from=/usr/lib/chromium out=/opt/browser
mkdir -p "$out/lib" "$out/etc" "$out/var/lib/dpkg" "$out/licenses"
cp -a "$from" "$out/chromium"
# Só servem para depurar a placa de vídeo.
rm -f "$out"/chromium/libVkLayer_* "$out"/chromium/libVkICD_* "$out"/chromium/*.TOC

# O NSS abre os módulos dele em tempo de execução: o ldd não os mostra.
{ ldd "$from/chromium-headless-shell" | awk '$2 == "=>" { print $3 }'; dpkg -L libnss3 | grep '\.so$'; } | sort -u > /tmp/libs
: > /tmp/packages
while read -r lib; do
  # Um dos dois caminhos costuma não ter dono; sem nenhum, a lista e os avisos sairiam sem ele.
  package="$(dpkg -S "$(realpath "$lib")" "$lib" 2>/dev/null | head -n1 | cut -d: -f1)"
  [ -n "$package" ] || { echo "nenhum pacote é dono de $lib" >&2; exit 1; }
  # A glibc precisa ser a da sandbox, a mesma do programa que carrega estas.
  [ "$package" != libc6 ] || continue
  cp -L "$lib" "$out/lib/"
  echo "$package" >> /tmp/packages
done < /tmp/libs

# A verificação de imagens acha as falhas conhecidas por esta lista.
# As fontes vêm todas de /usr/share/fonts, também as que outro pacote trouxe.
# Num arquivo à parte: dentro de um pipe, o erro do dpkg se perderia.
find "$from" /usr/share/fonts -type f -exec dpkg -S {} + > /tmp/owners
{ echo chromium-headless-shell; cut -d: -f1 /tmp/owners; } >> /tmp/packages
sort -u /tmp/packages > /tmp/shipped
while read -r package; do
  dpkg-query -s "$package"
  echo
done < /tmp/shipped > "$out/var/lib/dpkg/status"

# Os avisos de cada pacote que vai na imagem, e os textos comuns que eles citam. Sem o
# aviso de um deles, a imagem não é construída.
cp -rL /usr/share/common-licenses "$out/licenses/common-licenses"
{
  echo "O que vai nesta imagem, com o aviso de cada pacote em licenses/<pacote>. O código-fonte"
  echo "é o do pacote-fonte indicado, na mesma versão, em https://snapshot.debian.org."
  echo
  while read -r package; do
    cp -L "/usr/share/doc/$package/copyright" "$out/licenses/$package"
    dpkg-query -W -f '${Package} ${Version} (fonte: ${source:Package} ${source:Version})\n' "$package"
  done < /tmp/shipped
} > "$out/licenses/LEIAME.txt"
cp -L /etc/os-release "$out/etc/os-release"

cp -rL /usr/share/fonts "$out/fonts"
cat > "$out/etc/fonts.conf" <<'XML'
<?xml version="1.0"?>
<!DOCTYPE fontconfig SYSTEM "fonts.dtd">
<fontconfig>
  <dir>/opt/browser/fonts</dir>
  <cachedir prefix="xdg">fontconfig</cachedir>
  <alias><family>sans-serif</family><prefer><family>Liberation Sans</family></prefer></alias>
  <alias><family>serif</family><prefer><family>Liberation Serif</family></prefer></alias>
  <alias><family>monospace</family><prefer><family>Liberation Mono</family></prefer></alias>
</fontconfig>
XML
