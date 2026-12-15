package main

import (
	"encoding/json/v2"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"secure_hands/app/modules"
)

// openAPIOperation holds the members of an operation that the checks of the
// API description read.
type openAPIOperation struct {
	OperationID string         `json:"operationId"`
	Auth        string         `json:"x-sh-auth"`
	Scope       any            `json:"x-sh-scope"`
	CLI         any            `json:"x-sh-cli"`
	CLIReason   string         `json:"x-sh-cli-reason"`
	CLIVia      []string       `json:"x-sh-cli-via"`
	Reauth      string         `json:"x-sh-reauth"`
	RequestBody map[string]any `json:"requestBody"`
}

// TestOpenAPIDocument checks the embedded API description: OpenAPI 3.1.0,
// unique operation IDs, paths without the /api/v1 prefix, and the rules of
// the x-sh-* extensions of every operation (Documents/システム仕様.md).
func TestOpenAPIDocument(t *testing.T) {
	b, err := fs.ReadFile(apiFS, modules.OpenAPIFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OpenAPI    string                                 `json:"openapi"`
		Paths      map[string]map[string]openAPIOperation `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Enum       []string       `json:"enum"`
				Properties map[string]any `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.OpenAPI != "3.1.0" {
		t.Errorf("openapi = %q", doc.OpenAPI)
	}
	scopes := doc.Components.Schemas["Scope"].Enum
	if len(scopes) != 15 {
		t.Errorf("Scope has %d values, want 15", len(scopes))
	}
	ids := map[string]string{}
	for path, item := range doc.Paths {
		if strings.HasPrefix(path, "/api/") || !strings.HasPrefix(path, "/") {
			t.Errorf("path %s: paths are relative to /api/v1", path)
		}
		for method, op := range item {
			key := strings.ToUpper(method) + " " + path
			if op.OperationID == "" || ids[op.OperationID] != "" {
				t.Errorf("%s: operationId %q is empty or also used by %s", key, op.OperationID, ids[op.OperationID])
			}
			ids[op.OperationID] = key
			checkOperation(t, key, op, scopes, doc.Paths)
			if op.Reauth == "body" {
				ref, _ := op.RequestBody["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)["$ref"].(string)
				name := strings.TrimPrefix(ref, "#/components/schemas/")
				if _, ok := doc.Components.Schemas[name].Properties["reauth"]; !ok {
					t.Errorf("%s: x-sh-reauth body, but the body %q has no reauth member", key, name)
				}
			}
		}
	}
	if ids["getOpenAPI"] != "GET /openapi.json" {
		t.Errorf("getOpenAPI is %q", ids["getOpenAPI"])
	}
}

// checkOperation checks the x-sh-* extensions of the operation key.
func checkOperation(t *testing.T, key string, op openAPIOperation, scopes []string, paths map[string]map[string]openAPIOperation) {
	t.Helper()
	if !slices.Contains([]string{"public", "session", "any"}, op.Auth) {
		t.Errorf("%s: x-sh-auth %q", key, op.Auth)
	}
	switch s := op.Scope.(type) {
	case nil:
	case string:
		if op.Auth != "any" || !slices.Contains(scopes, s) {
			t.Errorf("%s: x-sh-scope %q with x-sh-auth %s", key, s, op.Auth)
		}
	case []any:
		if op.Auth != "any" || len(s) < 2 {
			t.Errorf("%s: x-sh-scope %v with x-sh-auth %s", key, s, op.Auth)
		}
		for _, v := range s {
			if v, ok := v.(string); !ok || !slices.Contains(scopes, v) {
				t.Errorf("%s: x-sh-scope value %v", key, v)
			}
		}
	default:
		t.Errorf("%s: x-sh-scope %v", key, s)
	}
	switch c := op.CLI.(type) {
	case string:
		if c == "-" {
			if op.Auth != "session" && key != "POST /auth/login" {
				t.Errorf(`%s: x-sh-cli "-" is only for session routes and POST /auth/login`, key)
			}
			if op.CLIReason == "" || len(op.CLIVia) > 0 {
				t.Errorf(`%s: x-sh-cli "-" needs x-sh-cli-reason and no x-sh-cli-via`, key)
			}
		} else if c == "" {
			t.Errorf("%s: empty x-sh-cli", key)
		}
	case []any:
		if len(c) < 2 {
			t.Errorf("%s: x-sh-cli array %v has fewer than two commands", key, c)
		}
		for _, v := range c {
			if v, ok := v.(string); !ok || v == "" || v == "-" {
				t.Errorf("%s: x-sh-cli value %v", key, v)
			}
		}
	default:
		t.Errorf("%s: x-sh-cli %v", key, c)
	}
	if len(op.CLIVia) > 0 && op.CLIReason == "" {
		t.Errorf("%s: x-sh-cli-via needs x-sh-cli-reason", key)
	}
	if op.CLIReason != "" && op.CLI != "-" && len(op.CLIVia) == 0 {
		t.Errorf(`%s: x-sh-cli-reason without "-" or x-sh-cli-via`, key)
	}
	for _, via := range op.CLIVia {
		method, path, _ := strings.Cut(via, " ")
		if _, ok := paths[path][strings.ToLower(method)]; !ok {
			t.Errorf("%s: x-sh-cli-via %q is not an operation", key, via)
		}
	}
	if op.Reauth != "" && (op.Reauth != "body" && op.Reauth != "header" || op.Auth != "any") {
		t.Errorf("%s: x-sh-reauth %q with x-sh-auth %s", key, op.Reauth, op.Auth)
	}
}
