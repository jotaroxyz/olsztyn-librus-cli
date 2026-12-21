//go:build windows

package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type commentEntry struct {
	path string
	line int
	text string
}

func repoRoot(t *testing.T) string {
	t.Helper()
	if _, file, _, ok := runtime.Caller(0); ok {
		if root, ok := findModuleRoot(filepath.Dir(file)); ok {
			return root
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root, ok := findModuleRoot(wd)
	if !ok {
		t.Fatal("cannot locate repository root")
	}
	return root
}

func findModuleRoot(dir string) (string, bool) {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func TestCommentRatchet(t *testing.T) {
	entries, err := collectComments(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		t.Errorf("ordinary Go comment at %s:%d:\n%s", entry.path, entry.line, entry.text)
	}
}

func collectComments(root string) ([]commentEntry, error) {
	fset := token.NewFileSet()
	var entries []commentEntry
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}
		for _, group := range file.Comments {
			var rawParts []string
			line := 0
			for _, comment := range group.List {
				if isDirective(comment.Text) {
					continue
				}
				if line == 0 {
					line = fset.Position(comment.Pos()).Line
				}
				rawParts = append(rawParts, comment.Text)
			}
			if len(rawParts) == 0 {
				continue
			}
			entries = append(entries, commentEntry{
				path: rel,
				line: line,
				text: strings.Join(rawParts, "\n"),
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

func isDirective(text string) bool {
	if strings.HasPrefix(text, "//go:") {
		return true
	}
	if strings.HasPrefix(text, "// +build") {
		return true
	}
	if strings.HasPrefix(text, "//line ") || text == "//line" {
		return true
	}
	if strings.HasPrefix(text, "/*line ") {
		return true
	}
	return false
}
