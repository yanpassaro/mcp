package sandbox

import (
	"image"
	"image/color"
	"testing"
)

func imageTestSource() *image.RGBA {
	src := image.NewRGBA(image.Rect(0, 0, 2, 2))
	src.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	src.SetRGBA(1, 0, color.RGBA{G: 255, A: 255})
	src.SetRGBA(0, 1, color.RGBA{B: 255, A: 255})
	src.SetRGBA(1, 1, color.RGBA{R: 255, G: 255, A: 255})
	return src
}

func TestImageRotate90(t *testing.T) {
	out, err := imageRotate(imageTestSource(), 90)
	if err != nil {
		t.Fatalf("rotação: %v", err)
	}
	b := out.Bounds()
	if b.Dx() != 2 {
		t.Fatalf("largura = %d, esperado 2", b.Dx())
	}
	if b.Dy() != 2 {
		t.Fatalf("altura = %d, esperado 2", b.Dy())
	}
	cases := []struct {
		x, y int
		want color.RGBA
	}{
		{1, 0, color.RGBA{R: 255, A: 255}},
		{1, 1, color.RGBA{G: 255, A: 255}},
		{0, 0, color.RGBA{B: 255, A: 255}},
		{0, 1, color.RGBA{R: 255, G: 255, A: 255}},
	}
	for _, c := range cases {
		got := out.At(c.x, c.y)
		if got != c.want {
			t.Fatalf("pixel (%d,%d) = %v, esperado %v", c.x, c.y, got, c.want)
		}
	}
}

func TestImageRotateInvalid(t *testing.T) {
	if _, err := imageRotate(imageTestSource(), 45); err == nil {
		t.Fatal("esperava erro para rotação de 45 graus")
	}
}

func TestImageScaleNearest(t *testing.T) {
	out := imageScale(imageTestSource(), 4, 4, "nearest")
	b := out.Bounds()
	if b.Dx() != 4 {
		t.Fatalf("largura = %d, esperado 4", b.Dx())
	}
	if b.Dy() != 4 {
		t.Fatalf("altura = %d, esperado 4", b.Dy())
	}
	if got := out.At(0, 0); got != (color.RGBA{R: 255, A: 255}) {
		t.Fatalf("pixel (0,0) = %v", got)
	}
	if got := out.At(3, 0); got != (color.RGBA{G: 255, A: 255}) {
		t.Fatalf("pixel (3,0) = %v", got)
	}
	if got := out.At(0, 3); got != (color.RGBA{B: 255, A: 255}) {
		t.Fatalf("pixel (0,3) = %v", got)
	}
}

func TestImageScaleBilinearKeepsSize(t *testing.T) {
	out := imageScale(imageTestSource(), 2, 2, "bilinear")
	b := out.Bounds()
	if b.Dx() != 2 {
		t.Fatalf("largura = %d, esperado 2", b.Dx())
	}
	if b.Dy() != 2 {
		t.Fatalf("altura = %d, esperado 2", b.Dy())
	}
	if got := out.At(0, 0); got != (color.RGBA{R: 255, A: 255}) {
		t.Fatalf("pixel (0,0) = %v, esperado vermelho", got)
	}
}

func TestImageCrop(t *testing.T) {
	out, err := imageCrop(imageTestSource(), 1, 1, 1, 1)
	if err != nil {
		t.Fatalf("recorte: %v", err)
	}
	if got := out.At(0, 0); got != (color.RGBA{R: 255, G: 255, A: 255}) {
		t.Fatalf("pixel recortado = %v", got)
	}
	if _, err := imageCrop(imageTestSource(), 1, 1, 2, 2); err == nil {
		t.Fatal("esperava erro para recorte fora dos limites")
	}
}

func TestImageTargetSize(t *testing.T) {
	cases := []struct {
		fit    string
		width  int
		height int
		wantW  int
		wantH  int
	}{
		{"stretch", 100, 50, 100, 50},
		{"contain", 100, 100, 100, 100},
		{"cover", 100, 100, 100, 100},
		{"stretch", 0, 50, 50, 50},
	}
	for _, c := range cases {
		gotW, gotH := imageTargetSize(100, 100, c.width, c.height, c.fit)
		if gotW != c.wantW {
			t.Fatalf("fit %q: largura = %d, esperado %d", c.fit, gotW, c.wantW)
		}
		if gotH != c.wantH {
			t.Fatalf("fit %q: altura = %d, esperado %d", c.fit, gotH, c.wantH)
		}
	}
}

func TestImageEncodeLoadRoundtrip(t *testing.T) {
	store := NewStore(t.TempDir())
	src := imageTestSource()
	data, err := imageEncode(src, "png", 0)
	if err != nil {
		t.Fatalf("codificar png: %v", err)
	}
	if _, err := store.WriteLimited("a.png", data, MAX_IMAGE_BYTES); err != nil {
		t.Fatalf("gravar png: %v", err)
	}
	img, format, err := imageLoad(store, "a.png")
	if err != nil {
		t.Fatalf("ler png: %v", err)
	}
	if format != "png" {
		t.Fatalf("formato = %q, esperado png", format)
	}
	b := img.Bounds()
	if b.Dx() != 2 {
		t.Fatalf("largura = %d, esperado 2", b.Dx())
	}
	if b.Dy() != 2 {
		t.Fatalf("altura = %d, esperado 2", b.Dy())
	}
	if !imageOpaque(img) {
		t.Fatal("esperava imagem opaca")
	}
}

func TestImageEncodeJPEGFlattens(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 1, 1))
	src.SetRGBA(0, 0, color.RGBA{R: 255, A: 128})
	if _, err := imageEncode(src, "jpeg", 80); err != nil {
		t.Fatalf("codificar jpeg: %v", err)
	}
	if _, err := imageEncode(src, "gif", 0); err != nil {
		t.Fatalf("codificar gif: %v", err)
	}
	if _, err := imageEncode(src, "webp", 0); err == nil {
		t.Fatal("esperava erro para formato não suportado")
	}
}
