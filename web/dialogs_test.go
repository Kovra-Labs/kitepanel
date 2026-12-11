package web

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The panel asks with its own dialogs (ConfirmModal, useConfirm), never the browser's:
// native alert/confirm/prompt block the page and cannot be styled or translated.
var (
	nativeWindow = regexp.MustCompile(`\bwindow\.(alert|confirm|prompt)\s*\(`)
	nativeBare   = regexp.MustCompile(`(^|[^\w.$])(alert|prompt)\s*\(`)
	// useConfirm() is always called with an options object: confirm({ ... }).
	nativeConfirm = regexp.MustCompile(`(^|[^\w.$])confirm\s*\(\s*[^{\s]`)
)

func TestNoNativeDialogs(t *testing.T) {
	err := filepath.WalkDir("src", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !(strings.HasSuffix(path, ".ts") || strings.HasSuffix(path, ".tsx")) {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(raw)
		for i, line := range strings.Split(src, "\n") {
			code := strings.TrimSpace(line)
			if strings.HasPrefix(code, "//") || strings.HasPrefix(code, "*") {
				continue
			}
			if nativeWindow.MatchString(line) || nativeBare.MatchString(line) || nativeConfirm.MatchString(line) {
				t.Errorf("%s:%d: native browser dialog; use ConfirmModal, useConfirm() or a toast: %s", path, i+1, code)
			}
		}
		// xterm asks with the browser's confirm() before opening a link unless given a linkHandler.
		if strings.Contains(src, "new XTerm(") && !strings.Contains(src, "linkHandler") {
			t.Errorf("%s: xterm without a linkHandler opens links through the browser's confirm()", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
