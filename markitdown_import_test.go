package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeMarkItDownTestReceipt(t *testing.T, root string, value any) string {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "markitdown-batch-receipt.json")
	if err := os.WriteFile(path, append(body, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProjectImportMarkItDownV2VerifiesSnapshotAndOutputEvidence(t *testing.T) {
	root := t.TempDir()
	snapshot := filepath.Join(root, "snapshot.html")
	markdown := filepath.Join(root, "snapshot.html.md")
	if err := os.WriteFile(snapshot, []byte("<h1>可靠来源</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(markdown, []byte("# 可靠来源\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sourceHash, _ := fileSHA256(snapshot)
	outputHash, _ := fileSHA256(markdown)
	receipt := writeMarkItDownTestReceipt(t, root, map[string]any{
		"schemaVersion": 2,
		"skillVersion":  "0.2.0", "runtimeVersion": "0.1.7",
		"status": "completed", "batchOutcome": "committed",
		"items": []map[string]any{{
			"source": "https://example.com/report", "sourceUri": "https://example.com/report",
			"sourceKind": "url", "snapshotPath": snapshot, "sourceSha256": sourceHash,
			"sourceFormat": "html", "sourceTitle": "可靠来源", "output": markdown,
			"outputSha256": outputHash, "outcome": "committed",
		}},
	})
	out := filepath.Join(root, "office-project.json")
	if err := projectImportMarkItDownCommand([]string{receipt, "--out", out}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var project officeProject
	if err := json.Unmarshal(body, &project); err != nil {
		t.Fatal(err)
	}
	if len(project.Sources) != 1 {
		t.Fatalf("expected one source, got %d", len(project.Sources))
	}
	phase := reflect.ValueOf(project.Goal).FieldByName("ProjectPhase")
	if phase.IsValid() && phase.String() != "intake" {
		t.Fatalf("expected an intake project, got %q", phase.String())
	}
	if phase.IsValid() {
		if err := validateOfficeProject(project); err != nil {
			t.Fatalf("imported project should validate: %v", err)
		}
	}
	source := project.Sources[0]
	if source.Path != snapshot || source.SHA256 != sourceHash || source.OutputSHA256 != outputHash {
		t.Fatalf("evidence was not preserved: %#v", source)
	}
	if source.Origin != "https://example.com/report" || source.SourceKind != "url" || source.Format != "html" {
		t.Fatalf("provenance was not preserved: %#v", source)
	}
}

func TestProjectImportMarkItDownV2RejectsOutputHashMismatch(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.txt")
	markdown := filepath.Join(root, "source.txt.md")
	_ = os.WriteFile(source, []byte("source"), 0o600)
	_ = os.WriteFile(markdown, []byte("# output\n"), 0o600)
	receipt := writeMarkItDownTestReceipt(t, root, map[string]any{
		"schemaVersion": 2, "status": "completed", "batchOutcome": "committed",
		"items": []map[string]any{{
			"source": source, "output": markdown, "outcome": "committed",
			"outputSha256": strings.Repeat("0", 64),
		}},
	})
	err := projectImportMarkItDownCommand([]string{receipt, "--out", filepath.Join(root, "office-project.json")})
	if err == nil || !strings.Contains(err.Error(), "output integrity") {
		t.Fatalf("expected output integrity failure, got %v", err)
	}
}

func TestProjectImportMarkItDownV1LocalReceiptRemainsCompatible(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.txt")
	markdown := filepath.Join(root, "source.txt.md")
	_ = os.WriteFile(source, []byte("source"), 0o600)
	_ = os.WriteFile(markdown, []byte("# output\n"), 0o600)
	receipt := writeMarkItDownTestReceipt(t, root, map[string]any{
		"skillVersion": "0.1.18", "runtimeVersion": "0.1.6", "status": "completed",
		"items": []map[string]any{{"source": source, "output": markdown, "outcome": "committed"}},
	})
	if err := projectImportMarkItDownCommand([]string{receipt, "--out", filepath.Join(root, "office-project.json")}); err != nil {
		t.Fatal(err)
	}
}
