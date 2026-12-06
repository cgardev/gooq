package codegen

import (
	"context"
	"database/sql"
	"database/sql/driver"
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

	bookSrc, err := os.ReadFile(filepath.Join(outDir, "book.gen.go"))
	if err != nil {
		t.Fatalf("read book.gen.go: %v", err)
	}
	if !strings.Contains(string(bookSrc), "package db") {
		t.Fatalf("book.gen.go missing default package db:\n%s", string(bookSrc))
	}
}

func TestGenerateEmptySchemaErrors(t *testing.T) {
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
}
