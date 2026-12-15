package security

import (
	"encoding/binary"
	"mime"
	"net/http"
	"path"
	"strings"
)

// Media types that the content type rules name.
const (
	OctetStream = "application/octet-stream"
	TextPlain   = "text/plain"
	typeZip     = "application/zip"
	typeAVIF    = "image/avif"
)

// SniffBytes is how many leading bytes DetectContentType reads.
const SniffBytes = 512

// Values of TypeCategory (files.type_category).
const (
	CategoryImage    = "image"
	CategoryVideo    = "video"
	CategoryAudio    = "audio"
	CategoryDocument = "document"
	CategoryArchive  = "archive"
	CategoryOther    = "other"
)

// extType is the media type of a file name extension. zipDocument marks a
// document stored as a ZIP archive, text a text format, and undetectable a
// format that DetectContentType does not recognize.
type extType struct {
	mime         string
	zipDocument  bool
	text         bool
	undetectable bool
}

// extTypes is the fixed table of extensions (lower case, without the dot).
var extTypes = map[string]extType{
	"png": {mime: "image/png"}, "apng": {mime: "image/png"},
	"jpg": {mime: "image/jpeg"}, "jpeg": {mime: "image/jpeg"}, "jpe": {mime: "image/jpeg"}, "jfif": {mime: "image/jpeg"},
	"gif": {mime: "image/gif"}, "webp": {mime: "image/webp"}, "bmp": {mime: "image/bmp"},
	"ico": {mime: "image/x-icon"}, "avif": {mime: typeAVIF},
	"svg":  {mime: "image/svg+xml"},
	"tif":  {mime: "image/tiff", undetectable: true},
	"tiff": {mime: "image/tiff", undetectable: true},
	"heic": {mime: "image/heic", undetectable: true},
	"heif": {mime: "image/heif", undetectable: true},
	"mp4":  {mime: "video/mp4"}, "m4v": {mime: "video/mp4"},
	"webm": {mime: "video/webm"},
	"mov":  {mime: "video/quicktime", undetectable: true},
	"mkv":  {mime: "video/x-matroska"},
	"avi":  {mime: "video/avi"},
	"mp3":  {mime: "audio/mpeg"}, "wav": {mime: "audio/wave"},
	"aif": {mime: "audio/aiff"}, "aiff": {mime: "audio/aiff"},
	"ogg": {mime: "application/ogg"}, "oga": {mime: "application/ogg"}, "ogv": {mime: "application/ogg"},
	"flac": {mime: "audio/flac", undetectable: true},
	"m4a":  {mime: "audio/mp4", undetectable: true},
	"pdf":  {mime: "application/pdf"},
	"txt":  {mime: TextPlain, text: true}, "log": {mime: TextPlain, text: true}, "ini": {mime: TextPlain, text: true},
	"csv": {mime: "text/csv", text: true}, "tsv": {mime: "text/tab-separated-values", text: true},
	"md": {mime: "text/markdown", text: true}, "json": {mime: "application/json", text: true},
	"yaml": {mime: "application/yaml", text: true}, "yml": {mime: "application/yaml", text: true},
	"rtf":  {mime: "application/rtf"},
	"doc":  {mime: "application/msword", undetectable: true},
	"xls":  {mime: "application/vnd.ms-excel", undetectable: true},
	"ppt":  {mime: "application/vnd.ms-powerpoint", undetectable: true},
	"docx": {mime: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", zipDocument: true},
	"xlsx": {mime: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", zipDocument: true},
	"pptx": {mime: "application/vnd.openxmlformats-officedocument.presentationml.presentation", zipDocument: true},
	"odt":  {mime: "application/vnd.oasis.opendocument.text", zipDocument: true},
	"ods":  {mime: "application/vnd.oasis.opendocument.spreadsheet", zipDocument: true},
	"odp":  {mime: "application/vnd.oasis.opendocument.presentation", zipDocument: true},
	"epub": {mime: "application/epub+zip", zipDocument: true},
	"zip":  {mime: typeZip},
	"gz":   {mime: "application/x-gzip"}, "tgz": {mime: "application/x-gzip"},
	"rar":  {mime: "application/x-rar-compressed"},
	"7z":   {mime: "application/x-7z-compressed", undetectable: true},
	"tar":  {mime: "application/x-tar", undetectable: true},
	"bz2":  {mime: "application/x-bzip2", undetectable: true},
	"xz":   {mime: "application/x-xz", undetectable: true},
	"zst":  {mime: "application/zstd", undetectable: true},
	"html": {mime: "text/html"}, "htm": {mime: "text/html"},
	"xml": {mime: "text/xml"}, "js": {mime: "text/javascript"}, "css": {mime: "text/css"},
	"wasm": {mime: "application/wasm"},
}

// safeTypes are the media types that a user's file is served with; every
// other type is served as application/octet-stream.
var safeTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/bmp": true,
	"image/x-icon": true, typeAVIF: true,
	"video/mp4": true, "video/webm": true, "audio/mpeg": true, "audio/wave": true, "audio/aiff": true,
	"application/ogg": true,
	"application/pdf": true, TextPlain: true, "text/csv": true, "application/epub+zip": true,
	typeZip: true, "application/x-gzip": true, "application/x-rar-compressed": true,
	"application/x-7z-compressed": true, "application/x-tar": true,
	"application/msword": true, "application/vnd.ms-excel": true, "application/vnd.ms-powerpoint": true,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   true,
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         true,
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": true,
	"application/vnd.oasis.opendocument.text":                                   true,
	"application/vnd.oasis.opendocument.spreadsheet":                            true,
	"application/vnd.oasis.opendocument.presentation":                           true,
}

// archiveTypes are the media types of the archive category.
var archiveTypes = map[string]bool{
	typeZip: true, "application/x-gzip": true, "application/gzip": true,
	"application/x-rar-compressed": true, "application/vnd.rar": true,
	"application/x-7z-compressed": true, "application/x-tar": true, "application/x-bzip2": true,
	"application/x-xz": true, "application/zstd": true,
}

// documentTypes are the media types of the document category besides
// text/*, the Office Open XML and the OpenDocument types.
var documentTypes = map[string]bool{
	"application/pdf": true, "application/msword": true, "application/vnd.ms-excel": true,
	"application/vnd.ms-powerpoint": true, "application/epub+zip": true, "application/rtf": true,
}

// hotlinkTypes maps each media type that a hotlink may serve to the
// extension of its URL and the extensions a file name may have.
var hotlinkTypes = map[string]struct {
	ext   string
	names []string
	video bool
}{
	"image/png":    {ext: "png", names: []string{"png", "apng"}},
	"image/jpeg":   {ext: "jpg", names: []string{"jpg", "jpeg", "jpe", "jfif"}},
	"image/gif":    {ext: "gif", names: []string{"gif"}},
	"image/webp":   {ext: "webp", names: []string{"webp"}},
	"image/bmp":    {ext: "bmp", names: []string{"bmp"}},
	"image/x-icon": {ext: "ico", names: []string{"ico"}},
	typeAVIF:       {ext: "avif", names: []string{"avif"}},
	"video/mp4":    {ext: "mp4", names: []string{"mp4", "m4v"}, video: true},
	"video/webm":   {ext: "webm", names: []string{"webm"}, video: true},
}

// DetectContentType returns the media type, without parameters, of content
// that starts with head (at most SniffBytes are read): image/avif for an
// AVIF file (IsAVIF), otherwise the result of http.DetectContentType.
func DetectContentType(head []byte) string {
	if len(head) > SniffBytes {
		head = head[:SniffBytes]
	}
	if IsAVIF(head) {
		return typeAVIF
	}
	mt, _, err := mime.ParseMediaType(http.DetectContentType(head))
	if err != nil {
		return OctetStream
	}
	return mt
}

// IsAVIF reports whether head is the start of an AVIF file: at least 12
// bytes, "ftyp" at bytes 4 to 7, a box length of 16 to 512 in the first 4
// bytes, and avif or avis as the major brand (bytes 8 to 11) or as one of
// the compatible brands (every 4 bytes from byte 16 to the end of the box).
func IsAVIF(head []byte) bool {
	if len(head) < 12 || string(head[4:8]) != "ftyp" {
		return false
	}
	boxLen := binary.BigEndian.Uint32(head[0:4])
	if boxLen < 16 || boxLen > 512 {
		return false
	}
	isAVIFBrand := func(b []byte) bool { return string(b) == "avif" || string(b) == "avis" }
	if isAVIFBrand(head[8:12]) {
		return true
	}
	end := min(int(boxLen), len(head))
	for i := 16; i+4 <= end; i += 4 {
		if isAVIFBrand(head[i : i+4]) {
			return true
		}
	}
	return false
}

// extensionOf returns the extension of name in lower case, without the
// dot, or "".
func extensionOf(name string) string {
	ext := path.Ext(name)
	if ext == "" || strings.ContainsAny(ext, `/\`) {
		return ""
	}
	return strings.ToLower(ext[1:])
}

// ResolveContentType returns the media type of a file from its name and
// the sniffed type of its content: the type of the extension when it agrees
// with the sniffed type, else the sniffed type when it says more than
// application/octet-stream or text/plain, else text/plain for text, else
// application/octet-stream. The extension agrees when the sniffed type is
// its type, application/zip for a ZIP based document, text/plain for a text
// format, or application/octet-stream for a format that cannot be sniffed.
func ResolveContentType(name, sniffed string) string {
	if e, ok := extTypes[extensionOf(name)]; ok {
		switch {
		case sniffed == e.mime,
			sniffed == typeZip && e.zipDocument,
			sniffed == TextPlain && e.text,
			sniffed == OctetStream && e.undetectable:
			return e.mime
		}
	}
	switch sniffed {
	case OctetStream, "":
		return OctetStream
	case TextPlain:
		return TextPlain
	}
	return sniffed
}

// TypeCategory returns the category of a media type: image, video, audio
// (with application/ogg), document (PDF, text, Office, OpenDocument, EPUB,
// RTF), archive, or other.
func TypeCategory(contentType string) string {
	major, _, _ := strings.Cut(contentType, "/")
	switch {
	case major == "image":
		return CategoryImage
	case major == "video":
		return CategoryVideo
	case major == "audio", contentType == "application/ogg":
		return CategoryAudio
	case major == "text", documentTypes[contentType],
		strings.HasPrefix(contentType, "application/vnd.openxmlformats-officedocument."),
		strings.HasPrefix(contentType, "application/vnd.oasis.opendocument."):
		return CategoryDocument
	case archiveTypes[contentType]:
		return CategoryArchive
	}
	return CategoryOther
}

// ServedContentType returns the Content-Type that a user's file of the
// stored type is served with: the type itself when it is on the safe list
// (text/plain without a charset), application/octet-stream otherwise.
func ServedContentType(contentType string) string {
	if safeTypes[contentType] {
		return contentType
	}
	return OctetStream
}

// HotlinkFormat returns the extension of the hotlink URL of a file with
// the stored type and name, and whether the format is a video. ok is false
// when the type is not one that a hotlink serves or the extension of the
// name does not match it.
func HotlinkFormat(contentType, name string) (ext string, video, ok bool) {
	h, found := hotlinkTypes[contentType]
	if !found {
		return "", false, false
	}
	nameExt := extensionOf(name)
	for _, n := range h.names {
		if n == nameExt {
			return h.ext, h.video, true
		}
	}
	return "", false, false
}

// HotlinkExtension returns the extension of the hotlink URL for a media
// type that a hotlink serves, or "".
func HotlinkExtension(contentType string) string {
	return hotlinkTypes[contentType].ext
}
