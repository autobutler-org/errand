package local

import (
	"errors"
	"strings"
	"testing"
)

func TestToolVersions(t *testing.T) {
	files := map[string]string{
		"go.mod":       "module x\n\ngo 1.27.5\n\nrequire example.com/go 1.2.3\n",
		".nvmrc":       "v26.15.1\n",
		"pubspec.yaml": "environment:\n  sdk: ^3.11.0\n  flutter: 3.50.4 # pinned\ndependencies:\n  flutter:\n    sdk: flutter\n",
	}
	file := func(name string) (string, error) {
		if text, ok := files[name]; ok {
			return text, nil
		}
		return "", errors.New("missing")
	}
	got, err := toolVersions([]string{"go", "node", "flutter", "sqlc@v1.32.0"}, file)
	if want := "go@1.27.5 node@26.15.1 flutter@3.50.4 sqlc@1.32.0"; err != nil || strings.Join(got, " ") != want {
		t.Errorf("got %q, %v", got, err)
	}
	files["go.mod"] = "go 1.27\ntoolchain go1.27.6\n"
	files[".nvmrc"] = "lts/*\n"
	delete(files, "pubspec.yaml")
	if got, err := toolVersions([]string{"go"}, file); err != nil || got[0] != "go@1.27.6" {
		t.Errorf("got %q, %v", got, err)
	}
	for tool, want := range map[string]string{
		"node":        "node@<version>",
		"flutter":     "no pubspec.yaml",
		"probe@1":     "cannot install",
		"go@1;reboot": "cannot use",
	} {
		if _, err := toolVersions([]string{tool}, file); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", tool, err)
		}
	}
}
