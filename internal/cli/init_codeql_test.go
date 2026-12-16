package cli

import (
	"strings"
	"testing"

	"github.com/VBenevides/Ouro/internal/languages"
)

func TestCodeQLLanguageNamesCoverNativeProfiles(t *testing.T) {
	for _, test := range []struct {
		language string
		want     []string
	}{
		{language: "cpp", want: []string{"cpp"}},
		{language: "c", want: []string{"cpp"}},
		{language: "java", want: []string{"java"}},
		{language: "csharp", want: []string{"csharp"}},
		{language: "typescript", want: []string{"javascript"}},
		{language: "rust", want: []string{}},
	} {
		got := codeQLLanguageNames([]languages.Detection{{Language: test.language, Supported: true}})
		if strings.Join(got, ",") != strings.Join(test.want, ",") {
			t.Fatalf("%s: languages = %v, want %v", test.language, got, test.want)
		}
	}
}

// TestCodeQLLanguageNamesShareOneAnalyzer keeps one entry for profiles that map
// to the same CodeQL language.
func TestCodeQLLanguageNamesShareOneAnalyzer(t *testing.T) {
	got := codeQLLanguageNames([]languages.Detection{
		{Language: "javascript", Supported: true},
		{Language: "typescript", Supported: true},
		{Language: "c", Supported: true},
		{Language: "cpp", Supported: true},
	})
	if strings.Join(got, ",") != "cpp,javascript" {
		t.Fatalf("languages = %v, want [cpp javascript]", got)
	}
}
