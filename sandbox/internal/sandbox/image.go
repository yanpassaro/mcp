package sandbox

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"path"
	"strings"

	lua "github.com/Shopify/go-lua"
)

func buildImage(L *lua.State, mnt, tmp *Store) int {
	t := newTable(L)

	setGoFunc(L, t, "info", func(l *lua.State) int {
		store, name, err := imageResolve(mnt, tmp, argString(l, 1))
		if err != nil {
			panic(err)
		}
		img, format, err := imageLoad(store, name)
		if err != nil {
			panic(err)
		}
		st, err := store.Stat(name)
		if err != nil {
			panic(ioErr("stat", name, err))
		}
		b := img.Bounds()
		pushAny(l, map[string]any{
			"format": format,
			"width":  b.Dx(),
			"height": b.Dy(),
			"opaque": imageOpaque(img),
			"bytes":  st.Size,
		})
		return 1
	})

	setGoFunc(L, t, "convert", func(l *lua.State) int {
		store, src, err := imageResolve(mnt, tmp, argString(l, 1))
		if err != nil {
			panic(err)
		}
		destStore, dest, err := imageResolve(mnt, tmp, argString(l, 2))
		if err != nil {
			panic(err)
		}
		img, _, err := imageLoad(store, src)
		if err != nil {
			panic(err)
		}
		n, err := imageWrite(destStore, dest, img, toAnyMap(l, 3))
		if err != nil {
			panic(err)
		}
		l.PushInteger(n)
		return 1
	})

	setGoFunc(L, t, "resize", func(l *lua.State) int {
		store, src, err := imageResolve(mnt, tmp, argString(l, 1))
		if err != nil {
			panic(err)
		}
		destStore, dest, err := imageResolve(mnt, tmp, argString(l, 2))
		if err != nil {
			panic(err)
		}
		opts := toAnyMap(l, 5)
		img, _, err := imageLoad(store, src)
		if err != nil {
			panic(err)
		}
		out := imageResize(img, int(argNum(l, 3)), int(argNum(l, 4)), opts)
		n, err := imageWrite(destStore, dest, out, opts)
		if err != nil {
			panic(err)
		}
		l.PushInteger(n)
		return 1
	})

	setGoFunc(L, t, "crop", func(l *lua.State) int {
		store, src, err := imageResolve(mnt, tmp, argString(l, 1))
		if err != nil {
			panic(err)
		}
		destStore, dest, err := imageResolve(mnt, tmp, argString(l, 2))
		if err != nil {
			panic(err)
		}
		img, _, err := imageLoad(store, src)
		if err != nil {
			panic(err)
		}
		out, err := imageCrop(img, int(argNum(l, 3)), int(argNum(l, 4)), int(argNum(l, 5)), int(argNum(l, 6)))
		if err != nil {
			panic(err)
		}
		n, err := imageWrite(destStore, dest, out, toAnyMap(l, 7))
		if err != nil {
			panic(err)
		}
		l.PushInteger(n)
		return 1
	})

	setGoFunc(L, t, "rotate", func(l *lua.State) int {
		store, src, err := imageResolve(mnt, tmp, argString(l, 1))
		if err != nil {
			panic(err)
		}
		destStore, dest, err := imageResolve(mnt, tmp, argString(l, 2))
		if err != nil {
			panic(err)
		}
		img, _, err := imageLoad(store, src)
		if err != nil {
			panic(err)
		}
		out, err := imageRotate(img, int(argNum(l, 3)))
		if err != nil {
			panic(err)
		}
		n, err := imageWrite(destStore, dest, out, toAnyMap(l, 4))
		if err != nil {
			panic(err)
		}
		l.PushInteger(n)
		return 1
	})

	setGoFunc(L, t, "thumb", func(l *lua.State) int {
		store, src, err := imageResolve(mnt, tmp, argString(l, 1))
		if err != nil {
			panic(err)
		}
		destStore, dest, err := imageResolve(mnt, tmp, argString(l, 2))
		if err != nil {
			panic(err)
		}
		opts := toAnyMap(l, 4)
		img, _, err := imageLoad(store, src)
		if err != nil {
			panic(err)
		}
		out := imageThumb(img, int(argNum(l, 3)), opts)
		n, err := imageWrite(destStore, dest, out, opts)
		if err != nil {
			panic(err)
		}
		l.PushInteger(n)
		return 1
	})

	setGoFunc(L, t, "base64", func(l *lua.State) int {
		store, name, err := imageResolve(mnt, tmp, argString(l, 1))
		if err != nil {
			panic(err)
		}
		data, err := store.ReadLimited(name, MAX_IMAGE_BYTES)
		if err != nil {
			panic(ioErr("ler", name, err))
		}
		_, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			panic(fmt.Errorf("imagem %q: %w", name, err))
		}
		l.PushString(fmt.Sprintf("data:image/%s;base64,%s", format, base64.StdEncoding.EncodeToString(data)))
		return 1
	})

	setGoFunc(L, t, "from_base64", func(l *lua.State) int {
		raw := argString(l, 1)
		if idx := strings.Index(raw, "base64,"); idx >= 0 {
			raw = raw[idx+len("base64,"):]
		}
		raw = strings.TrimSpace(raw)
		data, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			data, err = base64.RawStdEncoding.DecodeString(raw)
		}
		if err != nil {
			panic(fmt.Errorf("base64 inválido: %w", err))
		}
		store, name, err := imageResolve(mnt, tmp, argString(l, 2))
		if err != nil {
			panic(err)
		}
		n, err := store.WriteLimited(name, data, MAX_IMAGE_BYTES)
		if err != nil {
			panic(ioErr("escrever", name, err))
		}
		l.PushInteger(n)
		return 1
	})

	return t
}

func imageResolve(mnt, tmp *Store, p string) (*Store, string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return nil, "", fmt.Errorf("caminho da imagem vazio")
	}
	after, ok := strings.CutPrefix(p, "tmp:")
	if ok {
		return tmp, strings.TrimSpace(after), nil
	}
	return mnt, p, nil
}

func imageLoad(store *Store, name string) (image.Image, string, error) {
	data, err := store.ReadLimited(name, MAX_IMAGE_BYTES)
	if err != nil {
		return nil, "", ioErr("ler", name, err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("imagem %q: %w", name, err)
	}
	if cfg.Width <= 0 {
		return nil, "", fmt.Errorf("imagem %q: largura inválida (%d)", name, cfg.Width)
	}
	if cfg.Height <= 0 {
		return nil, "", fmt.Errorf("imagem %q: altura inválida (%d)", name, cfg.Height)
	}
	if int64(cfg.Width)*int64(cfg.Height) > MAX_IMAGE_PIXELS {
		return nil, "", fmt.Errorf("imagem %q excede %d pixels", name, MAX_IMAGE_PIXELS)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("imagem %q: %w", name, err)
	}
	return img, format, nil
}

func imageWrite(store *Store, name string, img image.Image, opts map[string]any) (int, error) {
	data, err := imageEncode(img, imageFormat(opts, name), int(optUint(opts, "quality", 85)))
	if err != nil {
		return 0, err
	}
	n, err := store.WriteLimited(name, data, MAX_IMAGE_BYTES)
	if err != nil {
		return 0, ioErr("escrever", name, err)
	}
	return n, nil
}

func imageFormat(opts map[string]any, name string) string {
	format := strings.ToLower(strings.TrimSpace(optString(opts, "format")))
	if format != "" {
		return format
	}
	return strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
}

func imageEncode(img image.Image, format string, quality int) ([]byte, error) {
	buf := bytes.Buffer{}
	switch format {
	case "jpg", "jpeg":
		quality = cmp.Or(quality, 85)
		if quality > 100 {
			quality = 100
		}
		if err := jpeg.Encode(&buf, imageFlatten(img), &jpeg.Options{Quality: quality}); err != nil {
			return nil, fmt.Errorf("codificar jpeg: %w", err)
		}
	case "gif":
		if err := gif.Encode(&buf, imageToRGBA(img), nil); err != nil {
			return nil, fmt.Errorf("codificar gif: %w", err)
		}
	case "", "png":
		if err := png.Encode(&buf, img); err != nil {
			return nil, fmt.Errorf("codificar png: %w", err)
		}
	default:
		return nil, fmt.Errorf("formato de imagem não suportado: %s", format)
	}
	return buf.Bytes(), nil
}

func imageResize(img image.Image, width, height int, opts map[string]any) image.Image {
	fit := strings.ToLower(strings.TrimSpace(optString(opts, "fit")))
	fit = cmp.Or(fit, "stretch")
	filter := strings.ToLower(strings.TrimSpace(optString(opts, "filter")))
	filter = cmp.Or(filter, "bilinear")
	b := img.Bounds()
	targetW, targetH := imageTargetSize(b.Dx(), b.Dy(), width, height, fit)
	scaled := imageScale(img, targetW, targetH, filter)
	if fit == "cover" {
		return imageCenter(scaled, width, height)
	}
	return scaled
}

func imageThumb(img image.Image, max int, opts map[string]any) image.Image {
	filter := strings.ToLower(strings.TrimSpace(optString(opts, "filter")))
	filter = cmp.Or(filter, "bilinear")
	b := img.Bounds()
	width, height := imageTargetSize(b.Dx(), b.Dy(), max, max, "contain")
	if !asBool(opts["upscale"], false) {
		if width > b.Dx() {
			width = b.Dx()
			height = b.Dy()
		}
	}
	return imageScale(img, width, height, filter)
}

func imageTargetSize(sw, sh, width, height int, fit string) (int, int) {
	if sw <= 0 {
		return 0, 0
	}
	if sh <= 0 {
		return 0, 0
	}
	if width <= 0 {
		if height <= 0 {
			return sw, sh
		}
		return sw * height / sh, height
	}
	if height <= 0 {
		return width, sh * width / sw
	}
	scaleW := float64(width) / float64(sw)
	scaleH := float64(height) / float64(sh)
	switch fit {
	case "contain":
		scale := math.Min(scaleW, scaleH)
		return imageDim(sw, scale), imageDim(sh, scale)
	case "cover":
		scale := math.Max(scaleW, scaleH)
		return imageDim(sw, scale), imageDim(sh, scale)
	}
	return width, height
}

func imageDim(size int, scale float64) int {
	v := int(math.Round(float64(size) * scale))
	if v < 1 {
		return 1
	}
	return v
}

func imageScale(img image.Image, width, height int, filter string) *image.RGBA {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	if filter == "nearest" {
		return imageNearest(img, width, height)
	}
	return imageBilinear(img, width, height)
}

func imageNearest(src image.Image, width, height int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	b := src.Bounds()
	for y := 0; y < height; y++ {
		sy := b.Min.Y + y*b.Dy()/height
		for x := 0; x < width; x++ {
			sx := b.Min.X + x*b.Dx()/width
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

func imageBilinear(src image.Image, width, height int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	b := src.Bounds()
	stepX := float64(b.Dx()) / float64(width)
	stepY := float64(b.Dy()) / float64(height)
	for y := 0; y < height; y++ {
		fy := (float64(y)+0.5)*stepY - 0.5
		y0 := int(math.Floor(fy))
		ty := fy - float64(y0)
		for x := 0; x < width; x++ {
			fx := (float64(x)+0.5)*stepX - 0.5
			x0 := int(math.Floor(fx))
			tx := fx - float64(x0)
			r00, g00, b00, a00 := imagePixel(src, b, x0, y0)
			r10, g10, b10, a10 := imagePixel(src, b, x0+1, y0)
			r01, g01, b01, a01 := imagePixel(src, b, x0, y0+1)
			r11, g11, b11, a11 := imagePixel(src, b, x0+1, y0+1)
			dst.SetRGBA(x, y, color.RGBA{
				R: imageClamp(imageLerp(imageLerp(r00, r10, tx), imageLerp(r01, r11, tx), ty)),
				G: imageClamp(imageLerp(imageLerp(g00, g10, tx), imageLerp(g01, g11, tx), ty)),
				B: imageClamp(imageLerp(imageLerp(b00, b10, tx), imageLerp(b01, b11, tx), ty)),
				A: imageClamp(imageLerp(imageLerp(a00, a10, tx), imageLerp(a01, a11, tx), ty)),
			})
		}
	}
	return dst
}

func imagePixel(src image.Image, b image.Rectangle, x, y int) (float64, float64, float64, float64) {
	if x < b.Min.X {
		x = b.Min.X
	}
	if y < b.Min.Y {
		y = b.Min.Y
	}
	if x >= b.Max.X {
		x = b.Max.X - 1
	}
	if y >= b.Max.Y {
		y = b.Max.Y - 1
	}
	r, g, blue, a := src.At(x, y).RGBA()
	return float64(r >> 8), float64(g >> 8), float64(blue >> 8), float64(a >> 8)
}

func imageLerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

func imageClamp(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func imageCrop(img image.Image, x, y, width, height int) (image.Image, error) {
	if width <= 0 {
		return nil, fmt.Errorf("largura do recorte inválida (%d)", width)
	}
	if height <= 0 {
		return nil, fmt.Errorf("altura do recorte inválida (%d)", height)
	}
	b := img.Bounds()
	if x < 0 {
		return nil, fmt.Errorf("x do recorte inválido (%d)", x)
	}
	if y < 0 {
		return nil, fmt.Errorf("y do recorte inválido (%d)", y)
	}
	if x+width > b.Dx() {
		return nil, fmt.Errorf("recorte ultrapassa a largura da imagem (%d > %d)", x+width, b.Dx())
	}
	if y+height > b.Dy() {
		return nil, fmt.Errorf("recorte ultrapassa a altura da imagem (%d > %d)", y+height, b.Dy())
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(dst, dst.Bounds(), img, image.Pt(b.Min.X+x, b.Min.Y+y), draw.Src)
	return dst, nil
}

func imageCenter(img image.Image, width, height int) image.Image {
	if width <= 0 {
		return img
	}
	if height <= 0 {
		return img
	}
	b := img.Bounds()
	if b.Dx() < width {
		return img
	}
	if b.Dy() < height {
		return img
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	x := b.Min.X + (b.Dx()-width)/2
	y := b.Min.Y + (b.Dy()-height)/2
	draw.Draw(dst, dst.Bounds(), img, image.Pt(x, y), draw.Src)
	return dst
}

func imageRotate(img image.Image, degrees int) (image.Image, error) {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	switch degrees {
	case 0, 360:
		return img, nil
	case 90:
		dst := image.NewRGBA(image.Rect(0, 0, sh, sw))
		for y := 0; y < sh; y++ {
			for x := 0; x < sw; x++ {
				dst.Set(sh-1-y, x, img.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst, nil
	case 180:
		dst := image.NewRGBA(image.Rect(0, 0, sw, sh))
		for y := 0; y < sh; y++ {
			for x := 0; x < sw; x++ {
				dst.Set(sw-1-x, sh-1-y, img.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst, nil
	case 270:
		dst := image.NewRGBA(image.Rect(0, 0, sh, sw))
		for y := 0; y < sh; y++ {
			for x := 0; x < sw; x++ {
				dst.Set(y, sw-1-x, img.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst, nil
	}
	return nil, fmt.Errorf("rotação suportada: 90, 180 ou 270 (recebido %d)", degrees)
}

func imageOpaque(img image.Image) bool {
	switch typed := img.(type) {
	case *image.RGBA:
		return typed.Opaque()
	case *image.RGBA64:
		return typed.Opaque()
	case *image.NRGBA:
		return typed.Opaque()
	case *image.NRGBA64:
		return typed.Opaque()
	case *image.Gray:
		return true
	case *image.Gray16:
		return true
	case *image.CMYK:
		return true
	case *image.YCbCr:
		return true
	case *image.Alpha:
		return false
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a != 0xffff {
				return false
			}
		}
	}
	return true
}

func imageToRGBA(img image.Image) *image.RGBA {
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst
}

func imageFlatten(img image.Image) image.Image {
	if imageOpaque(img) {
		return img
	}
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
	return dst
}
