//go:build ignore

// Command gobfixture prints the encoding/gob encodings of the Encryption
// column values that the migration script tests decode, as a JSON object of
// lower-case hexadecimal strings. Run it from the repository root with
// "go run scripts/migrate_gokapi/tests/gobfixture/main.go".
package main

import (
	"bytes"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
)

// encryptionInfo has the field names of the Encryption column in the data
// mapping table of the migration guide.
type encryptionInfo struct {
	IsEncrypted         bool
	IsEndToEndEncrypted bool
	DecryptionKey       []byte
	Nonce               []byte
}

func main() {
	key := bytes.Repeat([]byte{0xA5}, 32)
	nonce := bytes.Repeat([]byte{0x5A}, 12)
	values := []struct {
		name  string
		value encryptionInfo
	}{
		{"plain", encryptionInfo{}},
		{"server_side", encryptionInfo{IsEncrypted: true, DecryptionKey: key, Nonce: nonce}},
		{"end_to_end", encryptionInfo{IsEncrypted: true, IsEndToEndEncrypted: true}},
		{"key_only", encryptionInfo{DecryptionKey: key}},
	}
	out := map[string]string{}
	for _, v := range values {
		var buf bytes.Buffer
		if err := gob.NewEncoder(&buf).Encode(v.value); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		out[v.name] = hex.EncodeToString(buf.Bytes())
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
