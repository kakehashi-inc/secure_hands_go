// Translation keys of the names that the API sends.
import type { Scope } from '../api/types';

/** The key under "scopes" of a scope ("files:read" is "files_read"). */
type ScopeKey<S extends string> = S extends `${infer A}:${infer B}` ? `${A}_${B}` : never;

/** Returns the key under "scopes" of the translation of scope. */
export function scopeKey<S extends Scope>(scope: S): ScopeKey<S> {
    return scope.replace(':', '_') as ScopeKey<S>;
}
