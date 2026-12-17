package acctest

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The search has to look into every file, into the parts of a saved plan,
// where a compressed text is not to be seen, and into the private data of a
// resource, which is base64 within base64; and it must not report the
// configuration, where a test writes the text itself.
func TestFilesWith(t *testing.T) {
	t.Parallel()
	const secret = "a-secret-nobody-may-see"
	encode := func(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }
	private := func(value string) string { return `{"kept": "` + encode(`"`+value+`"`) + `"}` }
	dir := t.TempDir()
	var plan bytes.Buffer
	archive := zip.NewWriter(&plan)
	for name, content := range map[string]string{
		// Often enough that it is compressed, and so not to be seen in the
		// archive itself.
		"tfplan": strings.Repeat("the plan and "+secret+"\n", 50), "tfstate": "{}",
		// A plan has the private data as they are, with the values encoded.
		"private":             strings.Repeat(private(secret)+"\n", 50),
		"tfconfig/m-/main.tf": strings.Repeat(secret+"\n", 50),
	} {
		part, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".terraform"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{
		"main.tf":           []byte(secret),
		"terraform.tfstate": []byte(`{"secret": "` + secret + `"}`),
		".terraform/deep":   []byte(secret),
		"private.tfstate":   []byte(`{"private": "` + encode(private(secret)) + `"}`),
		"clean.tfstate":     []byte(`{"private": "` + encode(private("something else that is long enough")) + `"}`),
		"clean.log":         []byte("nothing here"),
		"saved":             plan.Bytes(),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := filesWith(t, dir, secret)
	slices.Sort(got)
	if want := []string{".terraform/deep", "private.tfstate", "saved:private", "saved:tfplan", "terraform.tfstate"}; !slices.Equal(got, want) {
		t.Errorf("filesWith() = %v, want %v", got, want)
	}
	if got := filesWith(t, dir, "in no file"); len(got) > 0 {
		t.Errorf("filesWith() of a text that is nowhere = %v", got)
	}
}
