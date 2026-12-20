package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupAloneOnlyPrints(t *testing.T) {
	c, _ := newCollection(t, users(2))
	out, code := c.run("setup")
	if code != 0 || !strings.Contains(out, "gru find") || !strings.Contains(out, "Environments: local") || !strings.Contains(out, "gru setup CLAUDE.md") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	for _, name := range []string{"CLAUDE.md", "AGENTS.md"} {
		if _, err := os.Stat(filepath.Join(c.root, name)); err == nil {
			t.Fatalf("gru setup with no file wrote %s", name)
		}
	}
}

func TestSetupAddsItsBlockOnceAndKeepsTheRest(t *testing.T) {
	c, _ := newCollection(t, users(2))
	file := filepath.Join(c.root, "CLAUDE.md")
	os.WriteFile(file, []byte("# Project notes\n\nKeep this line.\n"), 0o644)
	for range 2 {
		if out, code := c.run("setup", file); code != 0 || !strings.Contains(out, "CLAUDE.md") {
			t.Fatalf("exit %d: %s", code, out)
		}
	}
	raw, _ := os.ReadFile(file)
	text := string(raw)
	if !strings.HasPrefix(text, "# Project notes\n\nKeep this line.\n") || strings.Count(text, "<!-- gru:start -->") != 1 || strings.Count(text, "<!-- gru:end -->") != 1 || !strings.Contains(text, "gru explain") {
		t.Fatalf("after two runs the file is:\n%s", text)
	}
	// What stood after the block is kept too, and an old block is replaced, not added to.
	os.WriteFile(file, []byte("before\n<!-- gru:start -->\nold text\n<!-- gru:end -->\nafter\n"), 0o644)
	c.run("setup", file)
	raw, _ = os.ReadFile(file)
	if text = string(raw); !strings.HasPrefix(text, "before\n") || !strings.HasSuffix(text, "after\n") || strings.Contains(text, "old text") || !strings.Contains(text, "gru find") {
		t.Fatalf("an old block was not replaced in place:\n%s", text)
	}
}

func TestSetupCreatesTheFileAndPointsAtTheCollection(t *testing.T) {
	c, _ := newCollection(t, users(2))
	project := t.TempDir()
	os.Rename(c.root, filepath.Join(project, "api"))
	c.root = filepath.Join(project, "api")
	file := filepath.Join(project, "AGENTS.md")
	if out, code := c.run("setup", file); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	raw, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(raw), "`api/`") {
		t.Fatalf("the new file should say where the collection is: %v\n%s", err, raw)
	}
}

func TestSetupOutsideACollectionStillWorks(t *testing.T) {
	file := filepath.Join(t.TempDir(), "CLAUDE.md")
	out, code := cli{t: t, root: t.TempDir()}.run("setup", file)
	raw, _ := os.ReadFile(file)
	if code != 0 || !strings.Contains(string(raw), "gru find") || strings.Contains(string(raw), "Environments:") {
		t.Fatalf("exit %d, %s\n%s", code, out, raw)
	}
}
