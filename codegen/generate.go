package codegen

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// Options configures a code generation run.
type Options struct {
	// Schema is the database schema to introspect. It defaults to "public"
	// when empty.
	Schema string
	// OutDir is the directory into which the generated files are written. It
	// is created if it does not already exist.
	OutDir string
	// Package is the package name declared in the generated files. It defaults
	// to "db" when empty.
	Package string
	// TypeOverrides maps a column or SQL type onto a specific Go type. Keys are
	// matched most specific first: a fully qualified "schema.table.column" key
	// takes precedence over a normalized SQL type key (for example "uuid").
	// When no key matches a column, the default type mapping is used.
	TypeOverrides map[string]TypeOverride
}

// enumsFileName is the name of the shared file holding the generated enum type
// definitions. It is written only when at least one enum column is discovered.
const enumsFileName = "enums.gen.go"

// Generate introspects the provided database, emits typed accessors for every
// discovered table and view, and writes them as "<table>.gen.go" files into the
// configured output directory. When enum columns are present it additionally
// writes a shared "enums.gen.go" file holding the generated enum types. It
// returns the paths of the written files in deterministic order.
//
// Generate returns an error when introspection discovers no relations, ensuring
// that an empty or unreachable schema is reported rather than silently
// producing no output.
func validateAllTypeOverrides(overrides map[string]TypeOverride) error {
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := ValidateTypeOverride(overrides[k]); err != nil {
			return fmt.Errorf("type override %q: %w", k, err)
		}
	}
	return nil
}

// writeFileAtomic writes data to path via a sibling temp file and rename. New
// files are created with mode 0o666 so the process umask applies cleanly;
// existing files preserve their current permission bits.
func writeFileAtomic(path string, data []byte) error {
	existingPerm, hasExisting := existingFilePerm(path)
	createPerm := os.FileMode(0o666)
	if hasExisting {
		createPerm = 0o600
	}
	tmp, tmpPath, err := createTempSibling(path, createPerm)
	if err != nil {
		return err
	}
	if err := writeAndClose(tmp, data); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if hasExisting {
		if err := os.Chmod(tmpPath, existingPerm); err != nil {
			_ = os.Remove(tmpPath)
			return err
		}
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func existingFilePerm(path string) (os.FileMode, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	return info.Mode().Perm(), true
}

func createTempSibling(path string, perm os.FileMode) (*os.File, string, error) {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return nil, "", err
	}
	tmpPath := filepath.Join(dir, "."+base+"."+hex.EncodeToString(rnd[:])+".tmp")
	f, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return nil, "", err
	}
	return f, tmpPath, nil
}

func writeAndClose(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func Generate(ctx context.Context, db *sql.DB, opts Options) ([]string, error) {
	if err := validateAllTypeOverrides(opts.TypeOverrides); err != nil {
		return nil, err
	}
	schema := opts.Schema
	if schema == "" {
		schema = "public"
	}
	pkg := opts.Package
	if pkg == "" {
		pkg = "db"
	}

	tables, err := Introspect(ctx, db, schema)
	if err != nil {
		return nil, fmt.Errorf("introspecting schema %q: %w", schema, err)
	}
	if len(tables) == 0 {
		return nil, fmt.Errorf("no tables found in schema %q", schema)
	}

	if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
		return nil, fmt.Errorf("creating output directory: %w", err)
	}

	var written []string

	enums, err := emitEnums(pkg, collectEnums(tables))
	if err != nil {
		return nil, err
	}
	if enums != "" {
		path := filepath.Join(opts.OutDir, enumsFileName)
		if err := writeFileAtomic(path, []byte(enums)); err != nil {
			return nil, fmt.Errorf("writing %s: %w", path, err)
		}
		written = append(written, path)
	}

	for _, table := range tables {
		source, err := emitTable(pkg, schema, table, opts.TypeOverrides)
		if err != nil {
			return nil, err
		}

		path := filepath.Join(opts.OutDir, table.Name+".gen.go")
		if err := writeFileAtomic(path, []byte(source)); err != nil {
			return nil, fmt.Errorf("writing %s: %w", path, err)
		}
		written = append(written, path)
	}

	return written, nil
}
