package codegen

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateWritesTablesAndEnums(t *testing.T) {
	activeCatalog = fakeCatalog{
		relations: [][]driver.Value{
			{"book", "BASE TABLE"},
		},
		columns: [][]driver.Value{
			{"book", "id", "bigint", "NO", "int8"},
			{"book", "status", "USER-DEFINED", "NO", "book_status"},
		},
		enums: [][]driver.Value{
			{"book_status", "draft"},
			{"book_status", "published"},
		},
		primaryKeys: [][]driver.Value{
			{"book", "id"},
		},
	}

	db, err := sql.Open("gooqgenfake", "")
	if err != nil {
		t.Fatalf("open fake db: %v", err)
	}
	defer db.Close()

	outDir := filepath.Join(t.TempDir(), "db")
	written, err := Generate(context.Background(), db, Options{OutDir: outDir})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if len(written) != 2 {
		t.Fatalf("written = %v, want 2 files (enums + book)", written)
	}

	bookPath := filepath.Join(outDir, "book.gen.go")
	bookSrc, err := os.ReadFile(bookPath)
	if err != nil {
		t.Fatalf("read book.gen.go: %v", err)
	}
	if !strings.Contains(string(bookSrc), "package db") {
		t.Fatalf("book.gen.go missing default package db:\n%s", string(bookSrc))
	}

	// Regenerating preserves existing file permissions (e.g. 0600).
	if err := os.Chmod(bookPath, 0o600); err != nil {
		t.Fatalf("chmod 0600: %v", err)
	}
	if _, err := Generate(context.Background(), db, Options{OutDir: outDir}); err != nil {
		t.Fatalf("regenerate failed: %v", err)
	}
	info, err := os.Stat(bookPath)
	if err != nil {
		t.Fatalf("stat book.gen.go: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("regenerated perm = %o, want 0600", info.Mode().Perm())
	}
}

func TestGenerateEmptySchemaAndInvalidOverrides(t *testing.T) {
	activeCatalog = fakeCatalog{}

	db, err := sql.Open("gooqgenfake", "")
	if err != nil {
		t.Fatalf("open fake db: %v", err)
	}
	defer db.Close()

	_, err = Generate(context.Background(), db, Options{OutDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "no tables found") {
		t.Fatalf("Generate on empty schema = %v, want 'no tables found'", err)
	}

	// Unmatched invalid override must fail before writing any files.
	outDir := filepath.Join(t.TempDir(), "out")
	_, err = Generate(context.Background(), db, Options{
		OutDir: outDir,
		TypeOverrides: map[string]TypeOverride{
			"unused_col": {GoType: "string", Import: "github.com/google/uuid"},
		},
	})
	if err == nil {
		t.Fatalf("expected error for unused override import, got nil")
	}
	if _, statErr := os.Stat(outDir); !os.IsNotExist(statErr) {
		t.Fatalf("output directory should not be created on override validation failure")
	}
}

func TestValidateGoTypeExprAndOverrides(t *testing.T) {
	valid := []string{
		"string",
		"*uuid.UUID",
		"[]byte",
		"[16]byte",
		"map[string]int",
		"map[[2]int]string",
		"map[struct{ A int }]string",
		"sql.Null[time.Time]",
		"chan int",
		"func(int) error",
		"interface{ String() string }",
		"(int64)",
		"pkg.Generic[int, string]",
	}
	for _, expr := range valid {
		if err := ValidateGoTypeExpr(expr); err != nil {
			t.Errorf("ValidateGoTypeExpr(%q) = %v, want nil", expr, err)
		}
	}

	invalid := []string{
		"",
		"1 + 2",
		"[...]byte",
		"[-1]byte",
		"map[[]byte]int",
		"map[[2][]byte]int",
		"map[map[string]int]int",
		"map[func()]int",
		"map[struct{ B []byte }]int",
	}
	for _, expr := range invalid {
		if err := ValidateGoTypeExpr(expr); err == nil {
			t.Errorf("ValidateGoTypeExpr(%q) = nil, want error", expr)
		}
	}

	if err := ValidateGoTypeExpr("[N]byte"); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("ValidateGoTypeExpr([N]byte) = %v, want ErrUnsupported", err)
	}

	if err := ValidateTypeOverride(TypeOverride{GoType: "uuid.UUID", Import: "github.com/google/uuid"}); err != nil {
		t.Errorf("valid override failed: %v", err)
	}
	if err := ValidateTypeOverride(TypeOverride{GoType: "decimal.Decimal", Import: "gopkg.in/shopspring/decimal.v1"}); err != nil {
		t.Errorf("dotted version override failed: %v", err)
	}
	if err := ValidateTypeOverride(TypeOverride{GoType: "v2pkg.ID", Import: "example.com/v2pkg/v2"}); err != nil {
		t.Errorf("v2 suffix override failed: %v", err)
	}
	if err := ValidateTypeOverride(TypeOverride{GoType: "uuid.UUID", Import: "github.com/satori/go.uuid"}); err != nil {
		t.Errorf("mismatched package name override failed: %v", err)
	}
	for _, bad := range []TypeOverride{
		{GoType: "uuid.UUID", Import: "../local"},
		{GoType: "uuid.UUID", Import: `bad"path`},
		{GoType: "types.ID", Import: "example.com/db@v1/types"},
		{GoType: "string", Import: "github.com/google/uuid"},
	} {
		if err := ValidateTypeOverride(bad); err == nil {
			t.Errorf("ValidateTypeOverride(%+v) = nil, want error", bad)
		}
	}
}
