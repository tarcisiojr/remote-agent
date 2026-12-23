package controlplane

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"

	"remote-agents/internal/protocol"
)

const (
	// thumbWidth é a largura da miniatura, que a lista mostra em 16:9.
	thumbWidth = 480
	// maxThumbSize é o que o banco aceita.
	maxThumbSize = 128 << 10
	// sentQuality é a qualidade do JPEG refeito ao publicar.
	sentQuality = 90
)

// printTurns limita quantas imagens se abrem ao mesmo tempo: uma de 4096 por 4096 pontos
// ocupa 64 MB na memória, e a parte que vira miniatura, mais 36 MB.
var printTurns = make(chan struct{}, 2)

var errPrintImage = errors.New("o print não é uma imagem válida")

// openPrint confere e abre uma imagem que veio da sandbox. O tipo é o que ela é, e não o
// que ela diz ser. use roda com a vez tomada. As de 16 bits por cor, que o navegador não faz,
// ocupariam o dobro: são recusadas.
func openPrint(ctx context.Context, data []byte, use func(img image.Image, format string) error) error {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || len(data) > protocol.MaxPrintSize || config.Width > maxPrintSide || config.Height > maxPrintSide || deepColor(config.ColorModel) {
		return errPrintImage
	}
	select {
	case printTurns <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-printTurns }()
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return errPrintImage
	}
	return use(img, format)
}

func deepColor(m color.Model) bool {
	return m == color.RGBA64Model || m == color.NRGBA64Model || m == color.Gray16Model
}

// thumbnail reduz o topo da imagem, que é o que a lista mostra. Vazia, não coube.
func thumbnail(img image.Image) []byte {
	b := img.Bounds()
	area := image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+min(b.Dy(), max(1, b.Dx()*9/16)))
	from := image.NewRGBA(image.Rect(0, 0, area.Dx(), area.Dy()))
	draw.Draw(from, from.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(from, from.Bounds(), img, area.Min, draw.Over)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, shrink(from, thumbWidth), &jpeg.Options{Quality: 75}); err != nil || out.Len() > maxThumbSize {
		return nil
	}
	return out.Bytes()
}

// shrink reduz a imagem até a largura: cada ponto novo é a média dos que ele cobre.
func shrink(from *image.RGBA, width int) *image.RGBA {
	w, h := from.Rect.Dx(), from.Rect.Dy()
	if w <= width {
		return from
	}
	height := max(1, h*width/w)
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		top, bottom := y*h/height, max(y*h/height+1, (y+1)*h/height)
		for x := range width {
			left, right := x*w/width, max(x*w/width+1, (x+1)*w/width)
			var sum [4]int
			for sy := top; sy < bottom; sy++ {
				row := from.Pix[sy*from.Stride+left*4 : sy*from.Stride+right*4]
				for i, v := range row {
					sum[i%4] += int(v)
				}
			}
			count := (bottom - top) * (right - left)
			for i, v := range sum {
				out.Pix[y*out.Stride+x*4+i] = uint8(v / count) //nolint:gosec // a média de bytes é um byte
			}
		}
	}
	return out
}

// redrawn refaz a imagem só com os pontos dela: texto, localização e qualquer outro dado
// que venha no arquivo ficam de fora do que sai da plataforma.
func redrawn(ctx context.Context, data []byte) (out []byte, format string, err error) {
	err = openPrint(ctx, data, func(img image.Image, kind string) error {
		var buf bytes.Buffer
		var err error
		if format = kind; format == "png" {
			err = png.Encode(&buf, img)
		} else {
			err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: sentQuality})
		}
		out = buf.Bytes()
		return err
	})
	return out, format, err
}
