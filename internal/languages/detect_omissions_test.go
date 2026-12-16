package languages

import "testing"

func TestDetectWithOmissionsReportsDroppedSingleSource(t *testing.T) {
	root := t.TempDir()
	writeLanguageFixture(t, root, map[string]string{
		"hello.c":   "int main(void){return 0;}\n",
		"hello.cpp": "int main(){return 0;}\n",
	})
	detections, omissions, err := DetectWithOmissions(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(detections) != 0 {
		t.Fatalf("single sources became components: %+v", detections)
	}
	want := map[string]int{"c": 1, "cpp": 1}
	for _, omission := range omissions {
		if want[omission.Language] != omission.Files {
			t.Errorf("omission %+v, want one file", omission)
		}
		delete(want, omission.Language)
	}
	if len(want) != 0 {
		t.Fatalf("omissions missing for %v: %+v", want, omissions)
	}

	writeLanguageFixture(t, root, map[string]string{"second.c": "int b(void){return 0;}\n"})
	detections, omissions, err = DetectWithOmissions(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(detections) != 1 || detections[0].Language != "c" {
		t.Fatalf("two C sources did not become one component: %+v", detections)
	}
	for _, omission := range omissions {
		if omission.Language != "cpp" || omission.Files != 1 {
			t.Fatalf("unexpected omission after the second C source: %+v", omissions)
		}
	}

	writeLanguageFixture(t, root, map[string]string{"pyrightconfig.json": "{}"})
	_, omissions, err = DetectWithOmissions(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, omission := range omissions {
		if omission.Language == "python" {
			t.Fatalf("tool configuration without sources was reported as a source omission: %+v", omissions)
		}
	}
}
