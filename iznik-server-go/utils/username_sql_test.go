package utils

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// bareFullname matches a single-column read of a member's name, aliased or not.
var bareFullname = regexp.MustCompile(`(Select|Pluck)\("(\w+\.)?fullname"`)

// A bare fullname scanned into a string fails for a member who has none (Sentry GO-9K). Every
// single-column read of a member's name goes through UserNameSQL instead. A multi-column scan into
// a struct with a *string field copes with NULL and is not matched.
func TestNoBareFullnameSelect(t *testing.T) {
	var found []string
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "vendor" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, bare := range bareFullname.FindAllString(string(src), -1) {
			found = append(found, path+": "+bare)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Errorf("select utils.UserNameSQL instead of a bare fullname:\n%s", strings.Join(found, "\n"))
	}
}
