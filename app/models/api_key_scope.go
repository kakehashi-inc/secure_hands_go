package models

import "context"

// Scopes of api_key_scopes.scope.
const (
	ScopeFilesRead     = "files:read"
	ScopeFilesWrite    = "files:write"
	ScopeFilesDelete   = "files:delete"
	ScopeRequestsRead  = "requests:read"
	ScopeRequestsWrite = "requests:write"
	ScopeAPIKeysRead   = "api_keys:read"
	ScopeAPIKeysWrite  = "api_keys:write"
	ScopeMeRead        = "me:read"
	ScopeMeWrite       = "me:write"
	ScopeLogsRead      = "logs:read"
	ScopeLogsWrite     = "logs:write"
	ScopeUsersRead     = "users:read"
	ScopeUsersWrite    = "users:write"
	ScopeSettingsRead  = "settings:read"
	ScopeSettingsWrite = "settings:write"
)

// AllScopes lists every API key scope.
var AllScopes = []string{
	ScopeFilesRead, ScopeFilesWrite, ScopeFilesDelete, ScopeRequestsRead, ScopeRequestsWrite,
	ScopeAPIKeysRead, ScopeAPIKeysWrite, ScopeMeRead, ScopeMeWrite, ScopeLogsRead, ScopeLogsWrite,
	ScopeUsersRead, ScopeUsersWrite, ScopeSettingsRead, ScopeSettingsWrite,
}

// AddAPIKeyScope gives scope to the key; a scope already given is left
// unchanged.
func AddAPIKeyScope(ctx context.Context, q Querier, apiKeyID int64, scope string) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO api_key_scopes (api_key_id, scope) VALUES (?, ?)
		 ON CONFLICT (api_key_id, scope) DO NOTHING`, apiKeyID, scope)
	return err
}

// ListAPIKeyScopes returns the scopes of the key ordered by name.
func ListAPIKeyScopes(ctx context.Context, q Querier, apiKeyID int64) ([]string, error) {
	return queryRows(ctx, q, scanString,
		`SELECT scope FROM api_key_scopes WHERE api_key_id = ? ORDER BY scope`, apiKeyID)
}

// RemoveAPIKeyScope takes scope away from the key.
func RemoveAPIKeyScope(ctx context.Context, q Querier, apiKeyID int64, scope string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM api_key_scopes WHERE api_key_id = ? AND scope = ?`, apiKeyID, scope)
	return err
}

// ListAPIKeysScopes returns the scopes of the keys with ids, each list
// ordered by name, by key id. Keys without scopes are absent.
func ListAPIKeysScopes(ctx context.Context, q Querier, ids []int64) (map[int64][]string, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT api_key_id, scope FROM api_key_scopes
		  WHERE api_key_id IN (SELECT value FROM json_each(?)) ORDER BY api_key_id, scope`, int64sJSON(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var id int64
		var scope string
		if err := rows.Scan(&id, &scope); err != nil {
			return nil, err
		}
		out[id] = append(out[id], scope)
	}
	return out, rows.Err()
}
