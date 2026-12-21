package presidiocompat

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// The compat surface is stateless: it never writes to the vault or the
// store and never mints tokens. It cannot, as long as it reaches neither
// the store, the core service (which owns token minting and the vault)
// nor the policy layer. These tests pin that: a later change that wires
// one in fails here and has to argue for itself.

var forbiddenImports = []string{
	"github.com/anonde-io/anonde/internal/store",
	"github.com/anonde-io/anonde/internal/core",
	"github.com/anonde-io/anonde/internal/policy",
	"github.com/anonde-io/anonde/internal/api", // the parent: its server holds the store
}

func TestStateless_NoStoreVaultOrCoreImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v", err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		af, err := parser.ParseFile(fset, f, src, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, imp := range af.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			for _, bad := range forbiddenImports {
				if path == bad || strings.HasPrefix(path, bad+"/") {
					t.Errorf("%s imports %s: the compat surface must stay stateless", f, path)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no non-test files checked")
	}
}

func TestStateless_DepsCarryNoStorage(t *testing.T) {
	typ := reflect.TypeOf(Deps{})
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		desc := f.Type.String() + " " + f.Type.PkgPath()
		for _, bad := range []string{"store", "vault", "Vault", "Store", "core."} {
			if strings.Contains(desc, bad) {
				t.Errorf("Deps.%s has type %s: the compat surface must not reach storage", f.Name, desc)
			}
		}
	}
}
