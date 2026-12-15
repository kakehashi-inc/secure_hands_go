package security

import (
	"encoding/json/v2"
	"net/http"
	"os"
	"testing"
)

// sanitizeVectors is the content of testdata/sanitize_vectors.json.
type sanitizeVectors struct {
	Description string `json:"description"`
	Cases       []struct {
		Name     string `json:"name"`
		Input    string `json:"input"`
		Expected string `json:"expected"`
	} `json:"cases"`
}

func TestSanitizeFileNameVectors(t *testing.T) {
	data, err := os.ReadFile("../../../testdata/sanitize_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v sanitizeVectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Cases) == 0 {
		t.Fatal("sanitize_vectors.json lacks cases")
	}
	for _, c := range v.Cases {
		if got := SanitizeFileName(c.Input); got != c.Expected {
			t.Errorf("%s: SanitizeFileName(%q) = %q, want %q", c.Name, c.Input, got, c.Expected)
		}
		if got := SanitizeFileName(c.Expected); got != c.Expected {
			t.Errorf("%s: result is not stable: %q", c.Name, got)
		}
	}
}

func TestSanitizeFileNameInvalidUTF8(t *testing.T) {
	if got := SanitizeFileName("a\xffb.txt"); got != "a�b.txt" {
		t.Errorf("got %q", got)
	}
}

func TestZipEntryName(t *testing.T) {
	if got := ZipEntryName(`a<b>c:d"e|f?g*h/i.txt`); got != "a_b_c_d_e_f_g_h_i.txt" {
		t.Errorf("got %q", got)
	}
}

func TestContentDisposition(t *testing.T) {
	got := ContentDisposition("attachment", `報告 "50%";a\b.pdf`)
	want := `attachment; filename="__ _50___a_b.pdf"; filename*=UTF-8''%E5%A0%B1%E5%91%8A%20%2250%25%22%3Ba%5Cb.pdf`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestDetectAndResolveContentType(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n0000")
	html := []byte("<!DOCTYPE html><html><script>alert(1)</script>")
	avif := append([]byte("\x00\x00\x00\x1cftypmif1\x00\x00\x00\x00mif1avifmiaf"), make([]byte, 8)...)
	zip := []byte("PK\x03\x04rest")
	cases := []struct {
		name, file string
		head       []byte
		want       string
		category   string
		served     string
	}{
		{"png", "a.png", png, "image/png", CategoryImage, "image/png"},
		{"html named png", "a.png", html, "text/html", CategoryDocument, OctetStream},
		{"avif brand", "x.avif", avif, typeAVIF, CategoryImage, typeAVIF},
		{"docx", "r.docx", zip, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", CategoryDocument,
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"zip", "r.zip", zip, typeZip, CategoryArchive, typeZip},
		{"csv", "r.csv", []byte("a,b\n1,2\n"), "text/csv", CategoryDocument, "text/csv"},
		{"text with unknown extension", "r.weird", []byte("hello"), TextPlain, CategoryDocument, TextPlain},
		{"svg", "i.svg", []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`), "text/xml", CategoryDocument, OctetStream},
		{"7z", "a.7z", []byte("7z\xbc\xaf\x27\x1c\x00\x04"), "application/x-7z-compressed", CategoryArchive, "application/x-7z-compressed"},
		{"binary", "a.bin", []byte{0, 1, 2, 3, 0xfe}, OctetStream, CategoryOther, OctetStream},
	}
	for _, c := range cases {
		got := ResolveContentType(c.file, DetectContentType(c.head))
		if got != c.want {
			t.Errorf("%s: ResolveContentType = %q, want %q", c.name, got, c.want)
		}
		if cat := TypeCategory(got); cat != c.category {
			t.Errorf("%s: TypeCategory(%q) = %q, want %q", c.name, got, cat, c.category)
		}
		if served := ServedContentType(got); served != c.served {
			t.Errorf("%s: ServedContentType(%q) = %q, want %q", c.name, got, served, c.served)
		}
	}
	if http.DetectContentType(avif) == typeAVIF {
		t.Log("net/http recognizes AVIF now")
	}
}

func TestIsAVIF(t *testing.T) {
	box := func(n byte, major string, compat ...string) []byte {
		b := []byte{0, 0, 0, n}
		b = append(b, "ftyp"+major+"\x00\x00\x00\x00"...)
		for _, c := range compat {
			b = append(b, c...)
		}
		return b
	}
	cases := []struct {
		head []byte
		want bool
	}{
		{box(16, "avif"), true},
		{box(24, "mif1", "mif1", "avis"), true},
		{box(20, "mif1", "mif1", "avif"), false}, // avif lies past the box
		{box(15, "avif"), false},
		{box(16, "heic"), false},
		{[]byte("short"), false},
	}
	for i, c := range cases {
		if got := IsAVIF(c.head); got != c.want {
			t.Errorf("case %d: IsAVIF = %v, want %v", i, got, c.want)
		}
	}
}

func TestHotlinkFormat(t *testing.T) {
	cases := []struct {
		ct, name, ext string
		video, ok     bool
	}{
		{"image/png", "a.PNG", "png", false, true},
		{"image/png", "a.apng", "png", false, true},
		{"image/jpeg", "a.jfif", "jpg", false, true},
		{"image/png", "a.jpg", "", false, false},
		{"video/mp4", "m.m4v", "mp4", true, true},
		{"image/svg+xml", "a.svg", "", false, false},
		{"image/tiff", "a.tiff", "", false, false},
	}
	for _, c := range cases {
		ext, video, ok := HotlinkFormat(c.ct, c.name)
		if ext != c.ext || video != c.video || ok != c.ok {
			t.Errorf("HotlinkFormat(%q, %q) = %q %v %v", c.ct, c.name, ext, video, ok)
		}
	}
}
