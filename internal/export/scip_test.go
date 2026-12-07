package export_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jiazhoulvke/codemap/internal/analyze"
	"github.com/jiazhoulvke/codemap/internal/config"
	"github.com/jiazhoulvke/codemap/internal/export"
	_ "github.com/jiazhoulvke/codemap/internal/languages/golang"
	"github.com/jiazhoulvke/codemap/internal/storage"
	"github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"
)

func fixtureRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "testdata", "fixture"))
}

func TestExportSCIPProducesValidProto(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{Root: fixtureRoot(t), IndexPath: dbPath}
	if err := analyze.RunIndex(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}

	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	data, err := export.ExportSCIP(db, cfg.Root)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("empty SCIP output")
	}
	var index scip.Index
	if err := proto.Unmarshal(data, &index); err != nil {
		t.Fatalf("SCIP output is not valid protobuf: %v", err)
	}
	if len(index.Documents) == 0 {
		t.Fatal("SCIP index has no documents")
	}
	foundOccurrence := false
	for _, doc := range index.Documents {
		if len(doc.Occurrences) > 0 {
			foundOccurrence = true
			break
		}
	}
	if !foundOccurrence {
		t.Fatal("SCIP index has no occurrences")
	}
	if index.Metadata == nil || index.Metadata.ToolInfo.Name != "codemap" {
		t.Fatalf("SCIP metadata wrong: %+v", index.Metadata)
	}

	out := filepath.Join(t.TempDir(), "index.scip")
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// Regression for M2: SCIP ranges must be exactly three elements
// [startLine, startChar, endChar] for single-line symbols or four elements
// [startLine, startChar, endLine, endChar] for multi-line symbols. The old
// code emitted three elements with EndLine in the third slot, which SCIP
// interprets as endCharacter — corrupting every multi-line symbol's range.
func TestSCIPRangesWellFormed(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{Root: fixtureRoot(t), IndexPath: dbPath}
	if err := analyze.RunIndex(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	data, err := export.ExportSCIP(db, cfg.Root)
	if err != nil {
		t.Fatal(err)
	}
	var index scip.Index
	if err := proto.Unmarshal(data, &index); err != nil {
		t.Fatal(err)
	}
	if len(index.Documents) == 0 {
		t.Fatal("no documents in SCIP index")
	}

	multiLine := 0
	singleLine := 0
	checked := 0
	for _, doc := range index.Documents {
		if doc.PositionEncoding != scip.PositionEncoding_UTF8CodeUnitOffsetFromLineStart {
			t.Errorf("%s: PositionEncoding = %v, want UTF8", doc.RelativePath, doc.PositionEncoding)
		}
		for _, occ := range doc.Occurrences {
			r := scip.NewRangeUnchecked(occ.Range)
			switch len(occ.Range) {
			case 3:
				singleLine++
				if r.Start.Line != r.End.Line {
					t.Errorf("3-element range spans lines: %v in %s", occ.Range, doc.RelativePath)
				}
			case 4:
				multiLine++
				if r.Start.Line == r.End.Line {
					t.Errorf("4-element range is single-line: %v in %s", occ.Range, doc.RelativePath)
				}
			default:
				t.Fatalf("range has %d elements (want 3 or 4): %v", len(occ.Range), occ.Range)
			}
			if r.Start.Line < 0 || r.Start.Character < 0 || r.End.Line < 0 || r.End.Character < 0 {
				t.Errorf("negative range component: %v in %s", occ.Range, doc.RelativePath)
			}
			if r.End.Line < r.Start.Line || (r.End.Line == r.Start.Line && r.End.Character < r.Start.Character) {
				t.Errorf("end before start: %v in %s", occ.Range, doc.RelativePath)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("no occurrences to validate")
	}
	if singleLine == 0 || multiLine == 0 {
		t.Fatalf("expected both single- and multi-line ranges, got single=%d multi=%d", singleLine, multiLine)
	}
	t.Logf("validated %d ranges: %d single-line, %d multi-line", checked, singleLine, multiLine)
}

// Verify that a known multi-line declaration (p00.Greeter interface, lines
// 3-5 in testdata/fixture/p00/types.go) produces a correct four-element
// range with the real end line and a computed end character.
func TestSCIPMultiLineDefinitionRange(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "index.db")
	cfg := &config.Config{Root: fixtureRoot(t), IndexPath: dbPath}
	if err := analyze.RunIndex(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(dbPath, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	data, err := export.ExportSCIP(db, cfg.Root)
	if err != nil {
		t.Fatal(err)
	}
	var index scip.Index
	if err := proto.Unmarshal(data, &index); err != nil {
		t.Fatal(err)
	}

	// Decode the raw stored span for p00#Greeter to compare with SCIP output.
	var line, col, endLine int
	if err := db.QueryRow(
		`SELECT line,col,end_line FROM symbols WHERE symbol_id=?`,
		"go:example.com/fixture/p00#Greeter",
	).Scan(&line, &col, &endLine); err != nil {
		t.Fatal(err)
	}
	if endLine == line {
		t.Fatalf("precondition: Greeter is not multi-line (line=%d endLine=%d)", line, endLine)
	}

	wantSymbol := "codemap go example.com/fixture/p00 Greeter"
	found := false
	for _, doc := range index.Documents {
		for _, occ := range doc.Occurrences {
			if occ.Symbol != wantSymbol || occ.SymbolRoles&int32(scip.SymbolRole_Definition) == 0 {
				continue
			}
			found = true
			if len(occ.Range) != 4 {
				t.Fatalf("Greeter range has %d elements, want 4: %v", len(occ.Range), occ.Range)
			}
			r := scip.NewRangeUnchecked(occ.Range)
			if r.Start.Line != int32(line-1) || r.Start.Character != int32(col-1) || r.End.Line != int32(endLine-1) {
				t.Fatalf("Greeter range = %v, want start(%d,%d) endLine %d", occ.Range, line-1, col-1, endLine-1)
			}
			if r.End.Character <= 0 {
				t.Fatalf("Greeter endCharacter = %d, want > 0", r.End.Character)
			}
		}
	}
	if !found {
		t.Fatalf("Greeter definition occurrence not found (want symbol %q)", wantSymbol)
	}
}
