package modules

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"testing"
)

// riffWebP returns a WebP file whose first chunk is fourCC with payload,
// followed by pad zero bytes inside the RIFF container.
func riffWebP(fourCC string, payload []byte, pad int) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(4+8+len(payload)+pad))
	b.WriteString("WEBP" + fourCC)
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(payload)))
	b.Write(payload)
	b.Write(make([]byte, pad))
	return b.Bytes()
}

// vp8 returns the payload of a VP8 key frame of w by h pixels.
func vp8(w, h uint16, keyFrame bool) []byte {
	p := []byte{0, 0, 0, 0x9d, 0x01, 0x2a, 0, 0, 0, 0}
	if !keyFrame {
		p[0] = 1
	}
	binary.LittleEndian.PutUint16(p[6:], w)
	binary.LittleEndian.PutUint16(p[8:], h)
	return p
}

// vp8l returns the payload of a VP8L image of w by h pixels.
func vp8l(w, h uint32) []byte {
	p := []byte{0x2f, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(p[1:], (w-1)|(h-1)<<14)
	return p
}

// vp8x returns the payload of a VP8X header of a w by h canvas.
func vp8x(w, h int) []byte {
	p := make([]byte, 10)
	w, h = w-1, h-1
	p[4], p[5], p[6] = byte(w), byte(w>>8), byte(w>>16)
	p[7], p[8], p[9] = byte(h), byte(h>>8), byte(h>>16)
	return p
}

// pngImage returns a PNG image of w by h pixels.
func pngImage(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestInspectLogo(t *testing.T) {
	small := pngImage(t, 3, 2)
	cases := []struct {
		name        string
		data        []byte
		contentType string
		w, h        int // 0 for a rejected logo
	}{
		{"png", small, LogoPNG, 3, 2},
		{"png as webp", small, LogoWebP, 0, 0},
		{"png too wide", pngImage(t, MaxLogoSide+1, 1), LogoPNG, 0, 0},
		{"png signature only", small[:8], LogoPNG, 0, 0},
		{"gif", small, "image/gif", 0, 0},
		{"vp8", riffWebP("VP8 ", vp8(5, 7, true), 0), LogoWebP, 5, 7},
		{"vp8 with scale bits", riffWebP("VP8 ", vp8(0xc005, 0x4007, true), 0), LogoWebP, 5, 7},
		{"vp8 inter frame", riffWebP("VP8 ", vp8(5, 7, false), 0), LogoWebP, 0, 0},
		{"vp8 as png", riffWebP("VP8 ", vp8(5, 7, true), 0), LogoPNG, 0, 0},
		{"vp8l", riffWebP("VP8L", vp8l(300, 200), 0), LogoWebP, 300, 200},
		{"vp8l bad signature", riffWebP("VP8L", append([]byte{0x2e}, vp8l(3, 2)[1:]...), 0), LogoWebP, 0, 0},
		{"vp8x", riffWebP("VP8X", vp8x(MaxLogoSide, 1), 0), LogoWebP, MaxLogoSide, 1},
		{"vp8x too high", riffWebP("VP8X", vp8x(1, MaxLogoSide+1), 0), LogoWebP, 0, 0},
		{"other chunk", riffWebP("ALPH", vp8x(1, 1), 0), LogoWebP, 0, 0},
		{"riff longer than the file", riffWebP("VP8L", vp8l(3, 2), 0)[:24], LogoWebP, 0, 0},
		{"too large", riffWebP("VP8X", vp8x(1, 1), MaxLogoBytes), LogoWebP, 0, 0},
	}
	for _, c := range cases {
		got, err := InspectLogo(c.data, c.contentType)
		if c.w == 0 {
			if err != ErrLogoFormat {
				t.Errorf("%s: InspectLogo = %+v %v, want ErrLogoFormat", c.name, got, err)
			}
			continue
		}
		if err != nil || got != (LogoImage{ContentType: c.contentType, Width: c.w, Height: c.h}) {
			t.Errorf("%s: InspectLogo = %+v %v, want %dx%d", c.name, got, err, c.w, c.h)
		}
	}

	// A chunk longer than the RIFF container is rejected.
	data := riffWebP("VP8L", vp8l(3, 2), 0)
	binary.LittleEndian.PutUint32(data[16:], 100)
	if _, err := InspectLogo(data, LogoWebP); err != ErrLogoFormat {
		t.Errorf("long chunk = %v", err)
	}
}

func TestLogoTypeByExtension(t *testing.T) {
	for name, want := range map[string]string{
		"logo.png": LogoPNG, "Logo.PNG": LogoPNG, "dir.x/logo.webp": LogoWebP, "logo.WebP": LogoWebP,
		"logo.jpg": "", "png": "", "logo.png.txt": "",
	} {
		got, ok := LogoTypeByExtension(name)
		if got != want || ok != (want != "") {
			t.Errorf("LogoTypeByExtension(%s) = %q %v, want %q", name, got, ok, want)
		}
	}
}
