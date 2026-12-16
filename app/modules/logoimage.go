package modules

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image/png"
	"path/filepath"
	"strings"
)

// Limits and media types of the site logo.
const (
	// MaxLogoBytes is the largest logo file.
	MaxLogoBytes = 524288
	// MaxLogoSide is the largest width and height of the logo in pixels.
	MaxLogoSide = 4096
	// LogoPNG and LogoWebP are the media types of the logo.
	LogoPNG  = "image/png"
	LogoWebP = "image/webp"
)

// ErrLogoFormat is a logo that is not a PNG or WebP image of its media
// type, or whose width or height is outside 1 to MaxLogoSide.
var ErrLogoFormat = errors.New("the logo must be a PNG or WebP image of 1 to 4096 pixels on each side")

// LogoImage is the media type and the size in pixels of a checked logo.
type LogoImage struct {
	ContentType string
	Width       int
	Height      int
}

// pngSignature starts every PNG file.
var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// LogoTypeByExtension returns the media type of a logo file by the
// extension of its name (.png or .webp in any case).
func LogoTypeByExtension(name string) (string, bool) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return LogoPNG, true
	case ".webp":
		return LogoWebP, true
	}
	return "", false
}

// InspectLogo checks that data, at most MaxLogoBytes, is an image of
// contentType (LogoPNG or LogoWebP) by its signature and reads its size:
// for PNG from the IHDR chunk, for WebP from the header of the VP8, VP8L or
// VP8X chunk. Anything else, and a width or height outside 1 to
// MaxLogoSide, is ErrLogoFormat. The pixels are not decoded.
func InspectLogo(data []byte, contentType string) (LogoImage, error) {
	var w, h int
	var err error
	switch contentType {
	case LogoPNG:
		w, h, err = pngSize(data)
	case LogoWebP:
		w, h, err = webpSize(data)
	default:
		err = ErrLogoFormat
	}
	if err != nil || len(data) > MaxLogoBytes || w < 1 || h < 1 || w > MaxLogoSide || h > MaxLogoSide {
		return LogoImage{}, ErrLogoFormat
	}
	return LogoImage{ContentType: contentType, Width: w, Height: h}, nil
}

// pngSize returns the size of the PNG image data.
func pngSize(data []byte) (int, int, error) {
	if !bytes.HasPrefix(data, pngSignature) {
		return 0, 0, ErrLogoFormat
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, ErrLogoFormat
	}
	return cfg.Width, cfg.Height, nil
}

// webpSize returns the size of the WebP image data: the RIFF header with
// the form type WEBP and a length within data, then the first chunk, which
// must be VP8 (a key frame with its start code; 14-bit width and height),
// VP8L (signature 0x2f; 14-bit width and height minus one) or VP8X (24-bit
// canvas width and height minus one).
func webpSize(data []byte) (int, int, error) {
	if len(data) < 20 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return 0, 0, ErrLogoFormat
	}
	riffSize := uint64(binary.LittleEndian.Uint32(data[4:8]))
	chunkSize := uint64(binary.LittleEndian.Uint32(data[16:20]))
	if riffSize+8 > uint64(len(data)) || 20+chunkSize > riffSize+8 {
		return 0, 0, ErrLogoFormat
	}
	payload := data[20 : 20+chunkSize]
	switch string(data[12:16]) {
	case "VP8 ":
		if len(payload) < 10 || payload[0]&1 != 0 || !bytes.Equal(payload[3:6], []byte{0x9d, 0x01, 0x2a}) {
			return 0, 0, ErrLogoFormat
		}
		w := int(binary.LittleEndian.Uint16(payload[6:8]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(payload[8:10]) & 0x3fff)
		return w, h, nil
	case "VP8L":
		if len(payload) < 5 || payload[0] != 0x2f {
			return 0, 0, ErrLogoFormat
		}
		bits := binary.LittleEndian.Uint32(payload[1:5])
		return int(bits&0x3fff) + 1, int(bits>>14&0x3fff) + 1, nil
	case "VP8X":
		if len(payload) < 10 {
			return 0, 0, ErrLogoFormat
		}
		w := int(payload[4]) | int(payload[5])<<8 | int(payload[6])<<16
		h := int(payload[7]) | int(payload[8])<<8 | int(payload[9])<<16
		return w + 1, h + 1, nil
	}
	return 0, 0, ErrLogoFormat
}
