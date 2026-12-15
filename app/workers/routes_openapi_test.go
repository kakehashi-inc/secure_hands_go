package workers

import (
	"encoding/json/v2"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

// pendingOperationsFile lists, one per line in sorted order, the operation
// ids of Documents/openapi.json that have no route yet.
const pendingOperationsFile = "../../testdata/pending_operations.txt"

// routeOperation is what the route table must match of an operation.
type routeOperation struct {
	OperationID string `json:"operationId"`
	Auth        string `json:"x-sh-auth"`
	Scope       any    `json:"x-sh-scope"`
	Reauth      string `json:"x-sh-reauth"`
}

// scopes returns the x-sh-scope of op as a list.
func (op routeOperation) scopes() []string {
	switch s := op.Scope.(type) {
	case string:
		return []string{s}
	case []any:
		var out []string
		for _, v := range s {
			str, _ := v.(string)
			out = append(out, str)
		}
		return out
	}
	return nil
}

// authNames and reauthNames are the x-sh-auth and x-sh-reauth values of the
// route settings.
var (
	authNames   = map[authKind]string{authPublic: "public", authSession: "session", authAny: "any"}
	reauthNames = map[reauthMode]string{reauthNone: "", reauthBody: "body", reauthHeader: "header"}
)

// TestRoutesMatchOpenAPI checks the route table against Documents/openapi.json
// in both directions: the table registers on a new ServeMux without a
// conflict; every API route is an operation with the same method, path,
// x-sh-auth, x-sh-scope (in the same order) and x-sh-reauth; every
// operation has a route unless it is listed in pendingOperationsFile; and
// that list is sorted, without duplicates, of operations that exist and
// have no route.
func TestRoutesMatchOpenAPI(t *testing.T) {
	c := &core{}
	routes := c.routes()
	mux := http.NewServeMux()
	for _, rt := range routes {
		mux.Handle(rt.pattern, http.NotFoundHandler())
	}

	raw, err := os.ReadFile("../../Documents/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]routeOperation `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	ops := map[string]routeOperation{}
	byID := map[string]string{}
	for path, item := range doc.Paths {
		for method, op := range item {
			key := strings.ToUpper(method) + " " + path
			ops[key] = op
			byID[op.OperationID] = key
		}
	}
	text, err := os.ReadFile(pendingOperationsFile)
	if err != nil {
		t.Fatal(err)
	}
	pending := strings.Fields(string(text))
	if !slices.IsSorted(pending) || len(slices.Compact(slices.Clone(pending))) != len(pending) {
		t.Errorf("%s is not sorted or has duplicates", pendingOperationsFile)
	}

	routed := map[string]bool{}
	for _, rt := range routes {
		if !isAPIPattern(rt.pattern) {
			continue
		}
		method, path, _ := strings.Cut(rt.pattern, " ")
		key := method + " " + strings.TrimPrefix(path, "/api/v1")
		op, ok := ops[key]
		if !ok {
			t.Errorf("route %s has no operation", rt.pattern)
			continue
		}
		routed[key] = true
		if authNames[rt.auth] != op.Auth {
			t.Errorf("%s: auth %q, x-sh-auth %q", key, authNames[rt.auth], op.Auth)
		}
		if !slices.Equal(rt.scopes, op.scopes()) {
			t.Errorf("%s: scopes %v, x-sh-scope %v", key, rt.scopes, op.scopes())
		}
		if reauthNames[rt.reauth] != op.Reauth {
			t.Errorf("%s: reauth %q, x-sh-reauth %q", key, reauthNames[rt.reauth], op.Reauth)
		}
		if slices.Contains(pending, op.OperationID) {
			t.Errorf("%s (%s) has a route but is listed as pending", key, op.OperationID)
		}
	}
	for key, op := range ops {
		if !routed[key] && !slices.Contains(pending, op.OperationID) {
			t.Errorf("operation %s (%s) has no route and is not listed as pending", key, op.OperationID)
		}
	}
	for _, id := range pending {
		if byID[id] == "" {
			t.Errorf("pending operation %s is not in the API description", id)
		}
	}
}
