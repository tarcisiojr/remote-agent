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
  package="$(dpkg -S "$(realpath "$lib")" "$lib" 2>/dev/null | head -n1 | cut -d: -f1)"
  # A glibc precisa ser a da sandbox, a mesma do programa que carrega estas.
  [ "$package" != libc6 ] || continue
  cp -L "$lib" "$out/lib/"
  echo "$package" >> /tmp/packages
done < /tmp/libs

# A verificação de imagens acha as falhas conhecidas por esta lista.
printf '%s\n' chromium-headless-shell chromium-common fonts-liberation fonts-noto-color-emoji >> /tmp/packages
sort -u /tmp/packages | while read -r package; do
  dpkg-query -s "$package"
  echo
  cp -L "/usr/share/doc/$package/copyright" "$out/licenses/$package"
done > "$out/var/lib/dpkg/status"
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
