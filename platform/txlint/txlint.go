// Package txlint scans Go source for transactions that are not ended by their caller.
package txlint

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Config says which source to scan. Every path is relative to Root.
type Config struct {
	Root      string
	ScanRoots []string
	// Skip entries name files; an entry ending in "/" names a directory.
	Skip      []string
	Exempt    []string
	TxPackage string
}

type Report struct {
	Names, Defers, Goroutines []string
}

func Check(cfg Config) (Report, error) {
	files, err := parse(cfg)
	if err != nil {
		return Report{}, err
	}
	exempt := make(map[string]bool, len(cfg.Exempt))
	for _, rel := range cfg.Exempt {
		exempt[rel] = true
	}
	defers, goroutines := checkTransactions(files, exempt, cfg.TxPackage)
	return Report{
		Names:      checkNoTxParametersOrCallbacks(files, exempt),
		Defers:     defers,
		Goroutines: goroutines,
	}, nil
}

func skipped(rel string, skip []string) bool {
	for _, s := range skip {
		if rel == s || (strings.HasSuffix(s, "/") && strings.HasPrefix(rel, s)) {
			return true
		}
	}
	return false
}

func parse(cfg Config) (map[string]*ast.File, error) {
	fset := token.NewFileSet()
	files := make(map[string]*ast.File)
	for _, sub := range cfg.ScanRoots {
		err := filepath.WalkDir(filepath.Join(cfg.Root, sub), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(p, ".go") {
				return nil
			}
			rel, err := filepath.Rel(cfg.Root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if skipped(rel, cfg.Skip) {
				return nil
			}
			f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			files[rel] = f
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// txLocalName is the name a file uses for txPackage: its import alias, else the last path element.
func txLocalName(f *ast.File, txPackage string) string {
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil || p != txPackage {
			continue
		}
		if imp.Name != nil && imp.Name.Name != "_" && imp.Name.Name != "." {
			return imp.Name.Name
		}
	}
	return txPackage[strings.LastIndex(txPackage, "/")+1:]
}

var txMethodName = regexp.MustCompile(`[a-z0-9]Tx$`)

var allowedTxNames = map[string]bool{"BeginTx": true}

func isSqlxTx(e ast.Expr) bool {
	star, ok := e.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "sqlx" && sel.Sel.Name == "Tx"
}

func isTx(e ast.Expr, name string) bool {
	star, ok := e.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == name && sel.Sel.Name == "Tx"
}

func isStoreReceiver(recv *ast.FieldList) bool {
	if len(recv.List) != 1 {
		return false
	}
	t := recv.List[0].Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	id, ok := t.(*ast.Ident)
	return ok && id.Name == "Store"
}

func forbiddenName(name string) bool {
	if name == "WithTx" || name == "InTx" {
		return true
	}
	return txMethodName.MatchString(name) && !allowedTxNames[name]
}

func checkNoTxParametersOrCallbacks(files map[string]*ast.File, exempt map[string]bool) []string {
	var violations []string
	for rel, f := range files {
		if exempt[rel] {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Field:
				if isSqlxTx(n.Type) {
					violations = append(violations, rel+": *sqlx.Tx field or parameter")
				}
			case *ast.FuncDecl:
				if n.Recv != nil && isStoreReceiver(n.Recv) && forbiddenName(n.Name.Name) {
					violations = append(violations, rel+": method "+n.Name.Name)
				}
			case *ast.InterfaceType:
				for _, m := range n.Methods.List {
					for _, name := range m.Names {
						if forbiddenName(name.Name) {
							violations = append(violations, rel+": interface method "+name.Name)
						}
					}
				}
			case *ast.Ident:
				if n.Name == "InTx" || n.Name == "WithTx" {
					violations = append(violations, rel+": "+n.Name)
				}
			}
			return true
		})
	}
	sort.Strings(violations)
	return violations
}

func calleeName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	}
	return ""
}

var afterCommitNames = map[string]bool{"afterCommit": true, "afterCommitFn": true}

func returnsTx(ft *ast.FuncType, name string) bool {
	if ft == nil || ft.Results == nil {
		return false
	}
	for _, r := range ft.Results.List {
		if isTx(r.Type, name) {
			return true
		}
	}
	return false
}

// beginners are the names whose call leases a transaction: BeginTx plus every helper, interface
// method or func field that hands back a *<tx package>.Tx.
func beginners(files map[string]*ast.File, txPackage string) map[string]bool {
	names := map[string]bool{"BeginTx": true}
	for rel, f := range files {
		if strings.HasSuffix(rel, "_test.go") {
			continue
		}
		local := txLocalName(f, txPackage)
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if returnsTx(n.Type, local) {
					names[n.Name.Name] = true
				}
			case *ast.Field:
				if ft, ok := n.Type.(*ast.FuncType); ok && returnsTx(ft, local) {
					for _, name := range n.Names {
						names[name.Name] = true
					}
				}
			}
			return true
		})
	}
	return names
}

func isExpectChain(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	call, ok := sel.X.(*ast.CallExpr)
	return ok && calleeName(call.Fun) == "EXPECT"
}

func beginCall(e ast.Expr, names map[string]bool) bool {
	call, ok := e.(*ast.CallExpr)
	return ok && names[calleeName(call.Fun)] && !isExpectChain(call.Fun)
}

func isWithoutTxCall(n ast.Node) bool {
	call, ok := n.(*ast.CallExpr)
	return ok && calleeName(call.Fun) == "WithoutTx"
}

// usesCtxOutsideWithoutTx reports whether node mentions ctxName anywhere other than inside a WithoutTx call.
func usesCtxOutsideWithoutTx(node ast.Node, ctxName string) bool {
	found := false
	ast.Inspect(node, func(c ast.Node) bool {
		if found || isWithoutTxCall(c) {
			return false
		}
		if id, ok := c.(*ast.Ident); ok && id.Name == ctxName {
			found = true
		}
		return true
	})
	return found
}

func isRollbackDefer(s ast.Stmt, txName string) bool {
	d, ok := s.(*ast.DeferStmt)
	if !ok {
		return false
	}
	sel, ok := d.Call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Rollback" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == txName
}

func lastCommit(stmts []ast.Stmt, txName string) token.Pos {
	var last token.Pos
	for _, s := range stmts {
		ast.Inspect(s, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Commit" {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == txName && call.End() > last {
				last = call.End()
			}
			return true
		})
	}
	return last
}

type txScan struct {
	rel         string
	txLocalName string
	names       map[string]bool
	handled     map[*ast.CallExpr]bool
	rollup      []string
	goroot      []string
	pending     []*ast.CallExpr
}

// scanStmts checks each statement list: a leased transaction needs `defer <tx>.Rollback()` right
// after it (one err check may sit between), and nothing started in the open region may keep the
// transaction context.
func (sc *txScan) scanStmts(stmts []ast.Stmt) {
	for i, s := range stmts {
		as, ok := s.(*ast.AssignStmt)
		if !ok || len(as.Rhs) != 1 || !beginCall(as.Rhs[0], sc.names) {
			continue
		}
		sc.handled[as.Rhs[0].(*ast.CallExpr)] = true
		if len(as.Lhs) < 3 {
			sc.rollup = append(sc.rollup, sc.rel+": a BeginTx result must bind ctx, tx and err")
			continue
		}
		txID, _ := as.Lhs[1].(*ast.Ident)
		if txID == nil || txID.Name == "_" {
			sc.rollup = append(sc.rollup, sc.rel+": BeginTx handle is discarded")
			continue
		}
		rest := stmts[i+1:]
		deferred := len(rest) > 0 && isRollbackDefer(rest[0], txID.Name)
		if !deferred && len(rest) > 1 {
			switch rest[0].(type) {
			case *ast.IfStmt, *ast.ExprStmt:
				deferred = isRollbackDefer(rest[1], txID.Name)
			}
		}
		if !deferred && len(rest) > 0 {
			if ifs, isIf := rest[0].(*ast.IfStmt); isIf && len(ifs.Body.List) > 0 {
				deferred = isRollbackDefer(ifs.Body.List[0], txID.Name)
			}
		}
		if !deferred {
			sc.rollup = append(sc.rollup, sc.rel+": "+calleeName(as.Rhs[0].(*ast.CallExpr).Fun)+" is not followed by defer "+txID.Name+".Rollback()")
		}
		sc.openRegion(as, txID.Name, rest)
	}
}

func (sc *txScan) openRegion(as *ast.AssignStmt, txName string, rest []ast.Stmt) {
	ctxID, _ := as.Lhs[0].(*ast.Ident)
	if ctxID == nil || ctxID.Name == "_" {
		return
	}
	end := lastCommit(rest, txName)
	if end == token.NoPos && len(rest) > 0 {
		end = rest[len(rest)-1].End()
	}
	for _, s := range rest {
		ast.Inspect(s, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.GoStmt:
				if n.Pos() < end && usesCtxOutsideWithoutTx(n.Call, ctxID.Name) {
					sc.goroot = append(sc.goroot, sc.rel+": go statement started while the transaction is open uses its context without db.WithoutTx")
				}
			case *ast.CallExpr:
				if n.Pos() < end && afterCommitNames[calleeName(n.Fun)] {
					for _, a := range n.Args {
						if usesCtxOutsideWithoutTx(a, ctxID.Name) {
							sc.goroot = append(sc.goroot, sc.rel+": "+calleeName(n.Fun)+" runs while the transaction is open and receives its context without db.WithoutTx")
						}
					}
				}
			}
			return true
		})
	}
}

func (sc *txScan) walk(n ast.Node, handedUp bool) {
	ast.Inspect(n, func(c ast.Node) bool {
		switch c := c.(type) {
		case *ast.FuncDecl:
			if c.Body != nil {
				sc.walk(c.Body, returnsTx(c.Type, sc.txLocalName))
			}
			return false
		case *ast.FuncLit:
			sc.walk(c.Body, returnsTx(c.Type, sc.txLocalName))
			return false
		case *ast.BlockStmt:
			if !handedUp {
				sc.scanStmts(c.List)
			}
		case *ast.CaseClause:
			if !handedUp {
				sc.scanStmts(c.Body)
			}
		case *ast.CommClause:
			if !handedUp {
				sc.scanStmts(c.Body)
			}
		case *ast.CallExpr:
			if !handedUp && beginCall(c, sc.names) && !sc.handled[c] {
				sc.pending = append(sc.pending, c)
			}
		}
		return true
	})
}

func checkTransactions(files map[string]*ast.File, exempt map[string]bool, txPackage string) (defers, goroutines []string) {
	names := beginners(files, txPackage)
	for rel, f := range files {
		if exempt[rel] {
			continue
		}
		scanNames := names
		if strings.HasSuffix(rel, "_test.go") {
			scanNames = map[string]bool{"BeginTx": true}
		}
		sc := &txScan{rel: rel, txLocalName: txLocalName(f, txPackage), names: scanNames, handled: map[*ast.CallExpr]bool{}}
		sc.walk(f, false)
		for _, c := range sc.pending {
			if !sc.handled[c] {
				sc.rollup = append(sc.rollup, rel+": "+calleeName(c.Fun)+" result is not bound to ctx, tx, err")
			}
		}
		defers = append(defers, sc.rollup...)
		goroutines = append(goroutines, sc.goroot...)
	}
	sort.Strings(defers)
	sort.Strings(goroutines)
	return defers, goroutines
}
