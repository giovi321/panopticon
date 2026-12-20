package triage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const outsideMarker = "OUTSIDE-VAULT-MARKER md0"

// symlinkOrSkip creates a symlink, skipping the test where that is not permitted.
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are not available here: %v", err)
	}
}

func TestBundleAndSearchSkipSymlinksOutOfVault(t *testing.T) {
	b, _, v := fixture(t)
	outside := t.TempDir()
	note := filepath.Join(outside, "secret.md")
	write(t, note, "---\nhosts: [ORION]\nstatus: open\n---\n"+outsideMarker+"\n")
	dir := filepath.Join(outside, "dir")
	write(t, filepath.Join(dir, "inner.md"), outsideMarker+" inner\n")

	// Replace the node notes and add an issue note and a folder as symlinks.
	for _, f := range []string{"ORION.md", "WREN.md"} {
		if err := os.Remove(filepath.Join(v.DocsDir, f)); err != nil {
			t.Fatal(err)
		}
		symlinkOrSkip(t, note, filepath.Join(v.DocsDir, f))
	}
	symlinkOrSkip(t, note, filepath.Join(v.IssuesDir, "230 linked.md"))
	symlinkOrSkip(t, dir, filepath.Join(v.VaultDir, "linkdir"))
	symlinkOrSkip(t, note, filepath.Join(v.VaultDir, "top.md"))

	bd, err := b.Build(7, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(bd.Text, outsideMarker) {
		t.Errorf("bundle holds text from outside the vault")
	}

	tb := &Toolbox{Vault: v}
	tool, ok := tb.Find("search_docs")
	if !ok {
		t.Fatal("search_docs is not a tool")
	}
	out, err := tool.Run(context.Background(), json.RawMessage(`{"query":"outside-vault-marker"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, outsideMarker) || strings.Contains(strings.ToLower(out), "outside-vault-marker") {
		t.Errorf("search_docs returned text from outside the vault: %s", out)
	}
}

func TestBundleKeepsSymlinkInsideVault(t *testing.T) {
	b, _, v := fixture(t)
	real := filepath.Join(v.DocsDir, "ORION real.md")
	write(t, real, "# ORION\ninside link ok\n")
	if err := os.Remove(filepath.Join(v.DocsDir, "ORION.md")); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, "ORION real.md", filepath.Join(v.DocsDir, "ORION.md"))
	bd, err := b.Build(7, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := fileStatus(bd)["ops-notes/ORION.md"]; got != FileIncluded {
		t.Errorf("symlink inside the vault: status %q, want %q", got, FileIncluded)
	}
}

// A note folder outside vault_dir is skipped, not read.
func TestBundleSkipsNotesOutsideVaultDir(t *testing.T) {
	b, _, v := fixture(t)
	other := t.TempDir()
	write(t, filepath.Join(other, "ORION.md"), "# ORION\n"+outsideMarker+"\n")
	v.DocsDir = other
	v.IssuesDir = filepath.Join(other, "Issues")
	b.Vault = v
	bd, err := b.Build(7, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(bd.Text, outsideMarker) {
		t.Error("bundle read a note outside vault_dir")
	}
}
