package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// placeholder renders a grey yuv420p frame with centred lines of text: the text is drawn small in the
// built-in bitmap font and scaled up, so no font files are needed.
func placeholder(w, h int, lines ...string) []byte {
	const scale = 4
	sw, sh := w/scale, h/scale
	small := image.NewGray(image.Rect(0, 0, sw, sh))
	for i := range small.Pix {
		small.Pix[i] = 28
	}
	face := basicfont.Face7x13
	lineH := 18
	top := sh/2 - len(lines)*lineH/2 + 10
	for i, l := range lines {
		d := &font.Drawer{Dst: small, Src: image.NewUniform(color.Gray{Y: 150}), Face: face}
		if i == 0 {
			d.Src = image.NewUniform(color.Gray{Y: 210})
		}
		width := d.MeasureString(l).Round()
		d.Dot = fixed.P((sw-width)/2, top+i*lineH)
		d.DrawString(l)
	}
	frame := make([]byte, w*h*3/2)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			frame[y*w+x] = small.Pix[(y/scale)*small.Stride+x/scale]
		}
	}
	for i := w * h; i < len(frame); i++ {
		frame[i] = 128 // no colour
	}
	return frame
}

// iconPNG draws the web app's icon: a camera body with a lens, white on dark blue.
func iconPNG(size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	bg := color.RGBA{0x1c, 0x2b, 0x4a, 0xff}
	fg := color.RGBA{0xf2, 0xf4, 0xf8, 0xff}
	s := float64(size)
	inRoundRect := func(x, y, x0, y0, x1, y1, r float64) bool {
		cx := math.Max(x0+r, math.Min(x, x1-r))
		cy := math.Max(y0+r, math.Min(y, y1-r))
		return x >= x0 && x <= x1 && y >= y0 && y <= y1 && (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r
	}
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			x, y := float64(px)+0.5, float64(py)+0.5
			c := bg
			body := inRoundRect(x, y, 0.18*s, 0.32*s, 0.82*s, 0.74*s, 0.07*s)
			bump := inRoundRect(x, y, 0.38*s, 0.25*s, 0.62*s, 0.36*s, 0.03*s)
			d := math.Hypot(x-0.5*s, y-0.53*s)
			if (body || bump) && !(d < 0.15*s && d > 0.10*s) {
				c = fg
			}
			if body && d <= 0.10*s && d > 0 {
				c = fg
			}
			if d < 0.15*s && d > 0.10*s {
				c = bg
			}
			img.Set(px, py, c)
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}
