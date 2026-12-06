package codegen

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"unicode"
)

// ValidateImportPath checks that importPath is a syntactically valid, non-local
// Go import path suitable for a generated import declaration.
func ValidateImportPath(importPath string) error {
	if importPath == "" || strings.HasPrefix(importPath, "/") || strings.HasSuffix(importPath, "/") {
		return fmt.Errorf("invalid import path %q", importPath)
	}
	for _, r := range importPath {
		if r <= 0x20 || r == 0x7f || strings.ContainsRune(`"'`+"`"+`\`, r) {
			return fmt.Errorf("invalid character in import path %q", importPath)
		}
	}
	for _, seg := range strings.Split(importPath, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("invalid path segment in import path %q", importPath)
		}
	}
	return nil
}

// ValidateGoTypeExpr validates that expr is a syntactically valid Go type
// expression suitable for a generated Field[T] element. Full semantic
// type-checking is left to `go build` on the generated package.
func ValidateGoTypeExpr(expr string) error {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return errors.New("empty Go type expression")
	}
	src := "package p\nvar _ " + trimmed + "\n"
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, 0)
	if err != nil {
		return fmt.Errorf("invalid Go type %q: %w", expr, err)
	}
	if len(file.Decls) != 1 {
		return fmt.Errorf("invalid Go type %q: unexpected declarations", expr)
	}
	gd, ok := file.Decls[0].(*ast.GenDecl)
	if !ok || len(gd.Specs) != 1 {
		return fmt.Errorf("invalid Go type %q", expr)
	}
	vs, ok := gd.Specs[0].(*ast.ValueSpec)
	if !ok || vs.Type == nil || len(vs.Values) != 0 {
		return fmt.Errorf("invalid Go type %q", expr)
	}
	return validateTypeAST(vs.Type)
}

func validateTypeAST(e ast.Expr) error {
	switch t := e.(type) {
	case *ast.Ident, *ast.SelectorExpr:
		return nil
	case *ast.StarExpr:
		return validateTypeAST(t.X)
	case *ast.ParenExpr:
		return validateTypeAST(t.X)
	case *ast.ArrayType:
		return validateArrayType(t)
	case *ast.MapType:
		return validateMapType(t)
	case *ast.ChanType:
		return validateTypeAST(t.Value)
	case *ast.StructType:
		return validateFieldList(t.Fields)
	case *ast.InterfaceType:
		return validateFieldList(t.Methods)
	case *ast.FuncType:
		return validateFuncType(t)
	case *ast.IndexExpr:
		return validateIndexExpr(t.X, []ast.Expr{t.Index})
	case *ast.IndexListExpr:
		return validateIndexExpr(t.X, t.Indices)
	default:
		return fmt.Errorf("unsupported Go type construct %T", e)
	}
}

func validateArrayType(t *ast.ArrayType) error {
	if t.Len != nil {
		if _, isEllipsis := t.Len.(*ast.Ellipsis); isEllipsis {
			return fmt.Errorf("invalid array length [...]")
		}
		if err := validateArrayLength(t.Len); err != nil {
			return err
		}
	}
	return validateTypeAST(t.Elt)
}

func validateArrayLength(lenExpr ast.Expr) error {
	lit, ok := lenExpr.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return fmt.Errorf("%w: non-literal array length", errors.ErrUnsupported)
	}
	v, err := strconv.ParseInt(lit.Value, 0, 64)
	if err != nil || v < 0 {
		return fmt.Errorf("invalid array length %q", lit.Value)
	}
	return nil
}

func validateMapType(t *ast.MapType) error {
	if isNonComparableKey(t.Key) {
		return errors.New("map key type is not comparable")
	}
	if err := validateTypeAST(t.Key); err != nil {
		return err
	}
	return validateTypeAST(t.Value)
}

func isNonComparableKey(e ast.Expr) bool {
	switch t := e.(type) {
	case *ast.ParenExpr:
		return isNonComparableKey(t.X)
	case *ast.ArrayType:
		return t.Len == nil || isNonComparableKey(t.Elt)
	case *ast.MapType, *ast.FuncType:
		return true
	case *ast.StructType:
		return structHasNonComparableField(t)
	default:
		return false
	}
}

func structHasNonComparableField(st *ast.StructType) bool {
	if st.Fields == nil {
		return false
	}
	for _, f := range st.Fields.List {
		if isNonComparableKey(f.Type) {
			return true
		}
	}
	return false
}

func validateFieldList(fl *ast.FieldList) error {
	if fl == nil {
		return nil
	}
	for _, f := range fl.List {
		if err := validateTypeAST(f.Type); err != nil {
			return err
		}
	}
	return nil
}

func validateFuncType(ft *ast.FuncType) error {
	if err := validateFieldList(ft.Params); err != nil {
		return err
	}
	return validateFieldList(ft.Results)
}

func validateIndexExpr(base ast.Expr, args []ast.Expr) error {
	if err := validateTypeAST(base); err != nil {
		return err
	}
	for _, arg := range args {
		if err := validateTypeAST(arg); err != nil {
			return err
		}
	}
	return nil
}

func defaultPackageName(importPath string) string {
	parts := strings.Split(importPath, "/")
	last := parts[len(parts)-1]
	// Versioned module suffix (e.g. ".../v2") uses the preceding path segment.
	if len(parts) >= 2 && isMajorVersionSuffix(last) {
		last = parts[len(parts)-2]
	}
	if dot := strings.IndexByte(last, '.'); dot > 0 && isMajorVersionSuffix(last[dot+1:]) {
		last = last[:dot]
	}
	return last
}

func isMajorVersionSuffix(s string) bool {
	if len(s) < 2 || s[0] != 'v' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !unicode.IsDigit(rune(s[i])) {
			return false
		}
	}
	return true
}

func exprUsesQualifier(expr, qual string) bool {
	src := "package p\nvar _ " + strings.TrimSpace(expr) + "\n"
	file, err := parser.ParseFile(token.NewFileSet(), "", src, 0)
	if err != nil {
		return false
	}
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		if found {
			return false
		}
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == qual {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// ValidateTypeOverride checks that a TypeOverride has a valid Go type
// expression and, when Import is set, a valid import path referenced by GoType.
func ValidateTypeOverride(o TypeOverride) error {
	if err := ValidateGoTypeExpr(o.GoType); err != nil {
		return err
	}
	if o.Import == "" {
		return nil
	}
	if err := ValidateImportPath(o.Import); err != nil {
		return err
	}
	qual := defaultPackageName(o.Import)
	if !exprUsesQualifier(o.GoType, qual) {
		return fmt.Errorf("type override %q does not reference import %q (%s)", o.GoType, o.Import, qual)
	}
	return nil
}
