//go:build unix

package i18n

// osUILanguages is nil on Unix: the locale comes from the environment
// variables only.
var osUILanguages func() []string
