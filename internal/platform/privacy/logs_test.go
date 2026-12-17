package privacy_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// personal are log keys that name a player's personal data (Data Protection Act; docs/security/
// privacy-data-inventory.md). A log record may name a user id, a masked phone number or an alert id, never these.
var personal = map[string]bool{
	"msisdn": true, "phone": true, "phone_number": true, "email": true, "recipient": true,
	"name": true, "first_name": true, "second_name": true, "last_name": true, "full_name": true,
	"national_id": true, "id_number": true, "date_of_birth": true, "dob": true,
	"password": true, "token": true, "access_token": true, "refresh_token": true, "otp": true, "code": true,
	"balance": true, "balance_kes": true,
}

// TestLogs_NameNoPersonalData parses every Go file outside tests and fails if a slog call has a key that names
// personal data. It reads the keys (string literals in key position), so a value that is itself masked must be
// logged under a key that says so (for example "recipients" holding masked addresses).
func TestLogs_NameNoPersonalData(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repository root not found from %s", root)
	}
	fset := token.NewFileSet()
	checked := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "apps", "vendor", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != "slog" {
				return true
			}
			first := 1 // slog.Info(msg, kv...)
			switch {
			case strings.HasSuffix(sel.Sel.Name, "Context"):
				first = 2 // slog.InfoContext(ctx, msg, kv...)
			case sel.Sel.Name == "Log":
				first = 3 // slog.Log(ctx, level, msg, kv...)
			case sel.Sel.Name != "Info" && sel.Sel.Name != "Warn" && sel.Sel.Name != "Error" && sel.Sel.Name != "Debug":
				return true
			}
			checked++
			for i := first; i < len(call.Args); i += 2 {
				lit, ok := call.Args[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue // an slog.Attr or a computed key: not a literal key
				}
				key, _ := strconv.Unquote(lit.Value)
				if personal[strings.ToLower(key)] {
					t.Errorf("%s: a log record keyed %q names personal data: log an id or a masked value under another key",
						fset.Position(lit.Pos()), key)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 50 {
		t.Fatalf("only %d slog calls found: the walk is not reading the code", checked)
	}
}
