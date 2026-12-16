package quality

import "strings"

// codeQLLanguages maps an Ouro language profile to the CodeQL CLI language
// name. Several profiles share one CodeQL language.
var codeQLLanguages = map[string]string{
	"go":         "go",
	"python":     "python",
	"javascript": "javascript",
	"typescript": "javascript",
	"java":       "java",
	"csharp":     "csharp",
	"c":          "cpp",
	"cpp":        "cpp",
	"rust":       "rust",
}

// codeQLAliases accepts the names that GitHub code scanning uses for the same
// analyzers, so a copied workflow value still matches a detection.
var codeQLAliases = map[string]string{
	"javascript-typescript": "javascript",
	"java-kotlin":           "java",
	"c-cpp":                 "cpp",
}

// CodeQLLanguageName returns the CodeQL CLI language name for an Ouro profile.
func CodeQLLanguageName(language string) (string, bool) {
	name, ok := codeQLLanguages[strings.ToLower(strings.TrimSpace(language))]
	return name, ok
}

// normalizeCodeQLLanguage returns the CodeQL CLI language name for a configured
// value. It accepts the GitHub code scanning aliases.
func normalizeCodeQLLanguage(value string) (string, bool) {
	value = strings.ToLower(strings.TrimSpace(value))
	if name, ok := codeQLAliases[value]; ok {
		return name, true
	}
	return CodeQLLanguageName(value)
}
