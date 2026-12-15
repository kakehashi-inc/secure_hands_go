package main

import "embed"

//go:embed app/migrations/*.sql
var migrationsFS embed.FS

//go:embed all:frontend/dist
var frontendFS embed.FS

// legalFS holds the license of this software, its NOTICE and the licenses of
// the third-party software in the release.
//
//go:embed LICENSE NOTICE THIRD_PARTY_LICENSES.txt
var legalFS embed.FS
