package ownerlint

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const (
	modulePrefix   = "meerkat/"
	coreImportPref = "meerkat/services/core/"
	repoCorePrefix = "services/core/"
	ownerScanSkip  = "internal/infra/store/storetest/"
	literalSep     = "\x00"
	foldMarker     = " " + literalSep + " "
)

var ownerScanRoots = []string{"internal", "cmd"}

var (
	sqlGateRe   = regexp.MustCompile(`\b(INSERT\s+INTO|UPDATE|DELETE\s+FROM|TRUNCATE|FOR\s+(?:NO\s+KEY\s+)?UPDATE|FOR\s+(?:KEY\s+)?SHARE)\b`)
	writeStmtRe = regexp.MustCompile(`\b(insert into|update|delete from|truncate(?: table)?)(?: (?:only )?([a-z_][a-z0-9_]*(?:\.[a-z_][a-z0-9_]*)?))?(?: |\(|;|$)`)
	setWordRe   = regexp.MustCompile(`\bset\b`)
	setItemRe   = regexp.MustCompile(`^ ?\(? ?([a-z_][a-z0-9_]*(?: ?, ?[a-z_][a-z0-9_]*)*) ?\)? ?=`)
	fromWordRe  = regexp.MustCompile(`\bfrom\b`)
	lockRe      = regexp.MustCompile(`\bfor (no key update|key share|update|share)\b(?: of ([a-z_][a-z0-9_.]*(?: ?, ?[a-z_][a-z0-9_.]*)*))?`)
	fromRe      = regexp.MustCompile(`\b(?:from|join) (?:only )?([a-z_][a-z0-9_.]*)(?: (?:as )?([a-z_][a-z0-9_]*))?`)

	aliasStopSet = setOf("where", "join", "left", "right", "inner", "outer", "full", "cross", "natural", "on", "using",
		"set", "order", "group", "having", "limit", "offset", "for", "union", "returning", "values", "select",
		"window", "lateral", "except", "intersect", "fetch", "and", "or", "not", "with", "do", "when", "then",
		"else", "end", "as")
)

type ownerConfig struct {
	Services      []string                       `yaml:"services"`
	Tables        map[string]string              `yaml:"tables"`
	Packages      map[string]string              `yaml:"packages"`
	ColumnWrites  map[string]map[string][]string `yaml:"column_writes"`
	DynamicWrites map[string]string              `yaml:"dynamic_writes"`
}

type ownerTree struct {
	fset  *token.FileSet
	files map[string]*ast.File
}

type writeSite struct {
	File    string
	Line    int
	Func    string
	Table   string
	Verb    string
	Columns []string
	Dynamic bool
}

type ownerReport struct {
	Owner, Grant, Dynamic, Listing []string
}

type declEntry struct {
	expr    ast.Expr
	imports map[string]string
}

type folder struct {
	decls map[string]map[string]declEntry
}

func setOf(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, i := range items {
		m[i] = true
	}
	return m
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func collapse(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

func evalString(e ast.Expr, resolve func(string) (string, bool)) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		return s, err == nil
	case *ast.ParenExpr:
		return evalString(e.X, resolve)
	case *ast.Ident:
		return resolve(e.Name)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		l, ok := evalString(e.X, resolve)
		if !ok {
			return "", false
		}
		r, ok := evalString(e.Y, resolve)
		return l + r, ok
	}
	return "", false
}

// Error messages are skipped because "... for update: %w" would read as a lock clause.
func isErrorConstructor(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && ((pkg.Name == "fmt" && sel.Sel.Name == "Errorf") || (pkg.Name == "errors" && sel.Sel.Name == "New"))
}

func baseServerDir(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	require.NoError(t, err)
	return filepath.Clean(filepath.Join(wd, "..", "..", ".."))
}

func repoRootDir(t *testing.T) string {
	t.Helper()
	return filepath.Clean(filepath.Join(baseServerDir(t), "..", ".."))
}

func loadOwnerConfig(t *testing.T) ownerConfig {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRootDir(t), "database", "owners.yml"))
	require.NoError(t, err)
	var o ownerConfig
	require.NoError(t, yaml.Unmarshal(raw, &o))
	return o
}

func parseOwnerTree(t *testing.T) ownerTree {
	t.Helper()
	root := baseServerDir(t)
	fset := token.NewFileSet()
	files := make(map[string]*ast.File)
	for _, sub := range ownerScanRoots {
		err := filepath.WalkDir(filepath.Join(root, sub), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if strings.HasPrefix(rel, ownerScanSkip) {
				return nil
			}
			f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			files[repoCorePrefix+rel] = f
			return nil
		})
		require.NoError(t, err)
	}
	return ownerTree{fset: fset, files: files}
}

func parseOwnerSources(t *testing.T, srcs map[string]string) ownerTree {
	t.Helper()
	fset := token.NewFileSet()
	files := make(map[string]*ast.File, len(srcs))
	for name, src := range srcs {
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		require.NoError(t, err)
		files[name] = f
	}
	return ownerTree{fset: fset, files: files}
}

func importsOf(f *ast.File) map[string]string {
	out := make(map[string]string)
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil || !strings.HasPrefix(p, coreImportPref) {
			continue
		}
		name := path.Base(p)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		if name == "_" || name == "." {
			continue
		}
		out[name] = strings.TrimPrefix(p, modulePrefix)
	}
	return out
}

func qualifySelectors(e ast.Expr, imports map[string]string) ast.Expr {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return &ast.ParenExpr{Lparen: e.Lparen, X: qualifySelectors(e.X, imports), Rparen: e.Rparen}
	case *ast.BinaryExpr:
		return &ast.BinaryExpr{X: qualifySelectors(e.X, imports), OpPos: e.OpPos, Op: e.Op, Y: qualifySelectors(e.Y, imports)}
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok {
			if dir, ok := imports[x.Name]; ok {
				return &ast.Ident{NamePos: e.Pos(), Name: dir + "." + e.Sel.Name}
			}
		}
	}
	return e
}

func (f folder) fold(dir string, e ast.Expr, imports map[string]string, locals map[string]declEntry, visiting map[string]bool) (string, bool) {
	q := qualifySelectors(e, imports)
	return evalString(q, func(name string) (string, bool) {
		return f.resolve(dir, name, locals, visiting)
	})
}

func (f folder) resolve(dir, name string, locals map[string]declEntry, visiting map[string]bool) (string, bool) {
	d, n := dir, name
	qualified := strings.Contains(name, "/")
	if qualified {
		i := strings.LastIndex(name, ".")
		d, n = name[:i], name[i+1:]
	}
	entry, ok := f.decls[d][n]
	useLocals := false
	if !ok && !qualified {
		entry, ok = locals[n]
		useLocals = ok
	}
	if !ok {
		return foldMarker, true
	}
	key := d + "." + n
	if visiting[key] {
		return foldMarker, true
	}
	visiting[key] = true
	defer delete(visiting, key)
	var inner map[string]declEntry
	if useLocals {
		inner = locals
	}
	s, ok := f.fold(d, entry.expr, entry.imports, inner, visiting)
	if !ok {
		return foldMarker, true
	}
	return s, true
}

func localConsts(body *ast.BlockStmt, imports map[string]string) map[string]declEntry {
	locals := make(map[string]declEntry)
	ast.Inspect(body, func(n ast.Node) bool {
		ds, ok := n.(*ast.DeclStmt)
		if !ok {
			return true
		}
		gd, ok := ds.Decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			return true
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			if len(vs.Values) != len(vs.Names) {
				continue
			}
			for i, name := range vs.Names {
				locals[name.Name] = declEntry{expr: vs.Values[i], imports: imports}
			}
		}
		return true
	})
	return locals
}

func scanWrites(tree ownerTree) []writeSite {
	f := folder{decls: make(map[string]map[string]declEntry)}
	fileImports := make(map[string]map[string]string, len(tree.files))
	names := sortedKeys(tree.files)
	for _, name := range names {
		file := tree.files[name]
		dir := path.Dir(name)
		imps := importsOf(file)
		fileImports[name] = imps
		if f.decls[dir] == nil {
			f.decls[dir] = make(map[string]declEntry)
		}
		for _, d := range file.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || (gd.Tok != token.CONST && gd.Tok != token.VAR) {
				continue
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				if len(vs.Values) != len(vs.Names) {
					continue
				}
				for i, n := range vs.Names {
					f.decls[dir][n.Name] = declEntry{expr: vs.Values[i], imports: imps}
				}
			}
		}
	}

	var all []writeSite
	for _, name := range names {
		file := tree.files[name]
		dir := path.Dir(name)
		imps := fileImports[name]

		walk := func(root ast.Node, fn string, locals map[string]declEntry) {
			emit := func(e ast.Expr) bool {
				text, ok := f.fold(dir, e, imps, locals, map[string]bool{})
				if !ok {
					return false
				}
				line := tree.fset.Position(e.Pos()).Line
				for _, s := range sqlSites(text) {
					s.File, s.Line, s.Func = name, line, fn
					all = append(all, s)
				}
				return true
			}
			ast.Inspect(root, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					return !isErrorConstructor(n)
				case *ast.BasicLit:
					if n.Kind != token.STRING {
						return true
					}
					emit(n)
					return false
				case *ast.BinaryExpr:
					if n.Op != token.ADD {
						return true
					}
					return !emit(n)
				case *ast.SelectorExpr:
					x, ok := n.X.(*ast.Ident)
					if !ok {
						return true
					}
					target, ok := imps[x.Name]
					if !ok {
						return true
					}
					if _, ok := f.decls[target][n.Sel.Name]; !ok {
						return true
					}
					emit(n)
					return false
				}
				return true
			})
		}

		for _, d := range file.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				if d.Tok != token.CONST && d.Tok != token.VAR {
					continue
				}
				for _, spec := range d.Specs {
					vs := spec.(*ast.ValueSpec)
					for i, v := range vs.Values {
						fn := vs.Names[0].Name
						if len(vs.Values) == len(vs.Names) {
							fn = vs.Names[i].Name
						}
						walk(v, fn, nil)
					}
				}
			case *ast.FuncDecl:
				if d.Body != nil {
					walk(d.Body, d.Name.Name, localConsts(d.Body, imps))
				}
			}
		}
	}
	return mergeSites(all)
}

func mergeSites(all []writeSite) []writeSite {
	type key struct {
		File        string
		Line        int
		Table, Verb string
		Dynamic     bool
	}
	merged := make(map[key]*writeSite)
	var order []key
	for _, s := range all {
		k := key{s.File, s.Line, s.Table, s.Verb, s.Dynamic}
		if cur, ok := merged[k]; ok {
			cur.Columns = uniqSorted(append(cur.Columns, s.Columns...))
			continue
		}
		c := s
		c.Columns = uniqSorted(append([]string(nil), s.Columns...))
		merged[k] = &c
		order = append(order, k)
	}
	out := make([]writeSite, 0, len(order))
	for _, k := range order {
		out = append(out, *merged[k])
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Table != b.Table {
			return a.Table < b.Table
		}
		return a.Verb < b.Verb
	})
	return out
}

func uniqSorted(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func stripSchema(table string) string {
	if i := strings.LastIndex(table, "."); i >= 0 {
		return table[i+1:]
	}
	return table
}

func sqlSites(text string) []writeSite {
	if !sqlGateRe.MatchString(text) {
		return nil
	}
	c := collapse(text)
	var sites []writeSite
	var spans [][2]int
	for _, m := range lockRe.FindAllStringSubmatchIndex(c, -1) {
		spans = append(spans, [2]int{m[0], m[1]})
		of := ""
		if m[4] >= 0 {
			of = c[m[4]:m[5]]
		}
		verb := "FOR " + strings.ToUpper(c[m[2]:m[3]])
		for _, table := range lockTables(c, m[0], of) {
			sites = append(sites, writeSite{Table: table, Verb: verb})
		}
	}
	verbs := map[string]string{"insert into": "INSERT", "update": "UPDATE", "delete from": "DELETE", "truncate": "TRUNCATE", "truncate table": "TRUNCATE"}
	for _, m := range writeStmtRe.FindAllStringSubmatchIndex(c, -1) {
		inLock := false
		for _, sp := range spans {
			if m[0] >= sp[0] && m[0] < sp[1] {
				inLock = true
				break
			}
		}
		if inLock {
			continue
		}
		kw := c[m[2]:m[3]]
		site := writeSite{Verb: verbs[kw]}
		if m[4] >= 0 {
			site.Table = stripSchema(c[m[4]:m[5]])
		} else {
			site.Dynamic = true
		}
		if kw == "update" && site.Table == "set" && strings.HasSuffix(c[:m[0]], "do ") {
			continue
		}
		if kw == "update" && !site.Dynamic {
			site.Columns = setColumns(c, m[1])
		}
		sites = append(sites, site)
	}
	return sites
}

func lockTables(text string, lockStart int, ofList string) []string {
	if !fromWordRe.MatchString(text) {
		return nil
	}
	type fromMatch struct {
		start        int
		table, alias string
		isFrom       bool
	}
	var fms []fromMatch
	for _, m := range fromRe.FindAllStringSubmatchIndex(text, -1) {
		fm := fromMatch{start: m[0], table: stripSchema(text[m[2]:m[3]]), isFrom: strings.HasPrefix(text[m[0]:], "from")}
		if m[4] >= 0 {
			if alias := text[m[4]:m[5]]; !aliasStopSet[alias] {
				fm.alias = alias
			}
		}
		fms = append(fms, fm)
	}
	if ofList != "" {
		var out []string
		for _, name := range strings.Split(ofList, ",") {
			name = stripSchema(strings.TrimSpace(name))
			table := "?"
			for i := len(fms) - 1; i >= 0; i-- {
				if fms[i].start < lockStart && (fms[i].alias == name || fms[i].table == name) {
					table = fms[i].table
					break
				}
			}
			out = appendUnique(out, table)
		}
		return out
	}
	depthAt := func(i int) int { return strings.Count(text[:i], "(") - strings.Count(text[:i], ")") }
	depth := depthAt(lockStart)
	fromIdx := -1
	for i := len(fms) - 1; i >= 0; i-- {
		if fms[i].start < lockStart && fms[i].isFrom && depthAt(fms[i].start) == depth {
			fromIdx = i
			break
		}
	}
	if fromIdx < 0 {
		return []string{"?"}
	}
	out := []string{fms[fromIdx].table}
	for _, fm := range fms[fromIdx+1:] {
		if fm.start >= lockStart {
			break
		}
		if !fm.isFrom && depthAt(fm.start) == depth {
			out = appendUnique(out, fm.table)
		}
	}
	return out
}

func isWordByte(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func endsSetList(rest string) bool {
	for _, kw := range []string{"from", "where", "returning"} {
		if strings.HasPrefix(rest, kw) && (len(rest) == len(kw) || !isWordByte(rest[len(kw)])) {
			return true
		}
	}
	return false
}

func setColumns(text string, updateEnd int) []string {
	loc := setWordRe.FindStringIndex(text[updateEnd:])
	if loc == nil {
		return nil
	}
	rest := text[updateEnd+loc[1]:]
	var items []string
	depth, start, end := 0, 0, len(rest)
	inQuote := false
scan:
	for i := 0; i < len(rest); i++ {
		ch := rest[i]
		if ch == '\'' {
			inQuote = !inQuote
			continue
		}
		if inQuote {
			continue
		}
		switch ch {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				end = i
				break scan
			}
			depth--
		case ',':
			if depth == 0 {
				items = append(items, rest[start:i])
				start = i + 1
			}
		default:
			if depth == 0 && (i == 0 || !isWordByte(rest[i-1])) && endsSetList(rest[i:]) {
				end = i
				break scan
			}
		}
	}
	items = append(items, rest[start:end])
	var cols []string
	for _, item := range items {
		m := setItemRe.FindStringSubmatch(item)
		if m == nil {
			cols = append(cols, "?")
			continue
		}
		for _, c := range strings.Split(m[1], ",") {
			cols = append(cols, strings.TrimSpace(c))
		}
	}
	return uniqSorted(cols)
}

func checkOwnerWrites(sites []writeSite, o ownerConfig) ownerReport {
	type agg struct{ verbs, cols map[string]bool }
	newAgg := func() *agg { return &agg{verbs: map[string]bool{}, cols: map[string]bool{}} }
	var rep ownerReport
	byTable := make(map[string]map[string]*agg)
	dyn := make(map[string]*agg)
	dynService := make(map[string]string)

	for _, s := range sites {
		service := "none"
		if v, ok := o.Packages[path.Dir(s.File)]; ok {
			service = v
		}
		if s.Dynamic {
			key := s.File + "#" + s.Func
			if _, ok := o.DynamicWrites[key]; !ok {
				rep.Dynamic = append(rep.Dynamic, fmt.Sprintf("%s:%d ? %s %s (owner: ?) dynamic write not in dynamic_writes", s.File, s.Line, s.Verb, service))
				continue
			}
			if dyn[key] == nil {
				dyn[key] = newAgg()
			}
			dyn[key].verbs[s.Verb] = true
			dynService[key] = service
			continue
		}
		owner := "none"
		if v, ok := o.Tables[s.Table]; ok {
			owner = v
		}
		if byTable[s.Table] == nil {
			byTable[s.Table] = make(map[string]*agg)
		}
		if byTable[s.Table][service] == nil {
			byTable[s.Table][service] = newAgg()
		}
		a := byTable[s.Table][service]
		a.verbs[s.Verb] = true
		if s.Verb == "UPDATE" {
			for _, c := range s.Columns {
				a.cols[c] = true
			}
		}

		if service == owner && service != "none" {
			continue
		}
		line := fmt.Sprintf("%s:%d %s %s %s (owner: %s)", s.File, s.Line, s.Table, s.Verb, service, owner)
		grant, granted := o.ColumnWrites[s.Table][service]
		switch {
		case !granted:
			rep.Owner = append(rep.Owner, line)
		case strings.HasPrefix(s.Verb, "FOR "):
		case s.Verb == "UPDATE":
			allowed := setOf(grant...)
			cols := s.Columns
			if len(cols) == 0 {
				cols = []string{"?"}
			}
			var bad []string
			for _, c := range cols {
				if !allowed[c] {
					bad = append(bad, c)
				}
			}
			if len(bad) > 0 {
				rep.Grant = append(rep.Grant, line+" columns: "+strings.Join(bad, ","))
			}
		default:
			rep.Grant = append(rep.Grant, line)
		}
	}

	for _, key := range sortedKeys(o.DynamicWrites) {
		if dyn[key] == nil {
			rep.Dynamic = append(rep.Dynamic, key+" stale dynamic_writes entry")
		}
	}
	sort.Strings(rep.Owner)
	sort.Strings(rep.Grant)
	sort.Strings(rep.Dynamic)

	for _, table := range sortedKeys(byTable) {
		owner := "none"
		if v, ok := o.Tables[table]; ok {
			owner = v
		}
		var parts []string
		for _, service := range sortedKeys(byTable[table]) {
			a := byTable[table][service]
			var verbs []string
			for _, v := range sortedKeys(a.verbs) {
				if v == "UPDATE" && service != owner && len(a.cols) > 0 {
					v += " [" + strings.Join(sortedKeys(a.cols), " ") + "]"
				}
				verbs = append(verbs, v)
			}
			parts = append(parts, service+" "+strings.Join(verbs, ", "))
		}
		rep.Listing = append(rep.Listing, fmt.Sprintf("%s (owner: %s): %s", table, owner, strings.Join(parts, "; ")))
	}
	for _, key := range sortedKeys(dyn) {
		rep.Listing = append(rep.Listing, fmt.Sprintf("dynamic: %s (%s) %s", key, dynService[key], strings.Join(sortedKeys(dyn[key].verbs), ", ")))
	}
	return rep
}

func badOwnerEntries(repoRoot string, o ownerConfig) []string {
	services := setOf(o.Services...)
	var out []string
	for key, svc := range o.Packages {
		hasGo := false
		entries, err := os.ReadDir(filepath.Join(repoRoot, key))
		if err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
					hasGo = true
					break
				}
			}
		}
		if !hasGo {
			out = append(out, "packages "+key+": no Go source")
		}
		if !services[svc] {
			out = append(out, "packages "+key+": unknown service "+svc)
		}
	}
	for table, byService := range o.ColumnWrites {
		if _, ok := o.Tables[table]; !ok {
			out = append(out, "column_writes "+table+": unknown table")
		}
		for svc := range byService {
			if !services[svc] {
				out = append(out, "column_writes "+table+": unknown service "+svc)
			}
		}
	}
	sort.Strings(out)
	return out
}

func TestOwnerWrites(t *testing.T) {
	t.Parallel()
	owners := loadOwnerConfig(t)
	tree := parseOwnerTree(t)
	report := checkOwnerWrites(scanWrites(tree), owners)

	tests := []struct {
		name string
		got  []string
	}{
		{"every write has its owner", report.Owner},
		{"runs grant columns only", report.Grant},
		{"dynamic writes are declared", report.Dynamic},
		{"every package entry exists", badOwnerEntries(repoRootDir(t), owners)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := append([]string(nil), tt.got...)
			sort.Strings(got)
			assert.Empty(t, got, strings.Join(got, "\n"))
		})
	}
}

const (
	siteStoreA = "services/core/internal/infra/store/a.go"
	siteMeterB = "services/core/internal/infra/store/meterstore/b.go"
)

func storeSrc(body ...string) string {
	return "package store\n\n" + strings.Join(body, "\n") + "\n"
}

func constQ(name, sql string) string {
	return "const " + name + " = " + strconv.Quote(sql)
}

func TestScanWrites(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		srcs      map[string]string
		onlyFile  string
		keepLines bool
		want      []writeSite
	}{
		{
			name: "insert into a table",
			srcs: map[string]string{siteStoreA: storeSrc(constQ("q", "INSERT INTO accounts (id) VALUES ($1)"))},
			want: []writeSite{{File: siteStoreA, Func: "q", Table: "accounts", Verb: "INSERT"}},
		},
		{
			name: "insert into without a space",
			srcs: map[string]string{siteStoreA: storeSrc(constQ("q", "INSERT INTO accounts(id) VALUES ($1)"))},
			want: []writeSite{{File: siteStoreA, Func: "q", Table: "accounts", Verb: "INSERT"}},
		},
		{
			name: "update with an alias",
			srcs: map[string]string{siteStoreA: storeSrc(constQ("q", "UPDATE webhooks w SET status = $2 WHERE w.id = $1"))},
			want: []writeSite{{File: siteStoreA, Func: "q", Table: "webhooks", Verb: "UPDATE", Columns: []string{"status"}}},
		},
		{
			name: "delete from a table",
			srcs: map[string]string{siteStoreA: storeSrc(constQ("q", "DELETE FROM team_invites WHERE id = $1"))},
			want: []writeSite{{File: siteStoreA, Func: "q", Table: "team_invites", Verb: "DELETE"}},
		},
		{
			name: "truncate a table",
			srcs: map[string]string{siteStoreA: storeSrc(constQ("q", "TRUNCATE TABLE counters"))},
			want: []writeSite{{File: siteStoreA, Func: "q", Table: "counters", Verb: "TRUNCATE"}},
		},
		{
			name: "lock with an OF alias",
			srcs: map[string]string{siteStoreA: storeSrc(constQ("q", "SELECT w.id FROM webhooks w JOIN webhook_deliveries d ON d.webhook_id = w.id WHERE w.id = $1 FOR UPDATE OF d"))},
			want: []writeSite{{File: siteStoreA, Func: "q", Table: "webhook_deliveries", Verb: "FOR UPDATE"}},
		},
		{
			name: "lock without OF",
			srcs: map[string]string{siteStoreA: storeSrc(constQ("q", "SELECT id FROM webhooks WHERE id = $1 FOR NO KEY UPDATE"))},
			want: []writeSite{{File: siteStoreA, Func: "q", Table: "webhooks", Verb: "FOR NO KEY UPDATE"}},
		},
		{
			name: "lock without OF after a subquery",
			srcs: map[string]string{siteStoreA: storeSrc(constQ("q", "SELECT id FROM webhook_deliveries WHERE webhook_id IN (SELECT id FROM webhooks WHERE account_id = $1) FOR UPDATE"))},
			want: []writeSite{{File: siteStoreA, Func: "q", Table: "webhook_deliveries", Verb: "FOR UPDATE"}},
		},
		{
			name: "lock without OF over a join",
			srcs: map[string]string{siteStoreA: storeSrc(constQ("q", "SELECT d.id FROM webhook_deliveries d JOIN webhooks w ON w.id = d.webhook_id FOR UPDATE SKIP LOCKED"))},
			want: []writeSite{
				{File: siteStoreA, Func: "q", Table: "webhook_deliveries", Verb: "FOR UPDATE"},
				{File: siteStoreA, Func: "q", Table: "webhooks", Verb: "FOR UPDATE"},
			},
		},
		{
			name: "lock fragment joined at the call",
			srcs: map[string]string{siteStoreA: storeSrc(
				constQ("sel", "SELECT id FROM webhooks WHERE id = $1"),
				constQ("lock", " FOR KEY SHARE"),
				"func Get() { use(sel + lock) }",
			)},
			want: []writeSite{{File: siteStoreA, Func: "Get", Table: "webhooks", Verb: "FOR KEY SHARE"}},
		},
		{
			name: "concatenated constant",
			srcs: map[string]string{siteStoreA: storeSrc(
				constQ("webhookCols", "id, status"),
				"const q = "+strconv.Quote("UPDATE webhooks SET status = $2 WHERE id = $1 RETURNING ")+" + webhookCols",
			)},
			want: []writeSite{{File: siteStoreA, Func: "q", Table: "webhooks", Verb: "UPDATE", Columns: []string{"status"}}},
		},
		{
			name: "cross package sql constant",
			srcs: map[string]string{
				siteStoreA: storeSrc(constQ("SqlClearAccountStop", "UPDATE accounts SET stopped_at = NULL WHERE id = $1")),
				siteMeterB: "package meterstore\n\nimport \"meerkat/services/core/internal/infra/store\"\n\nfunc Grant() {\n\texec(store.SqlClearAccountStop)\n}\n",
			},
			keepLines: true,
			want: []writeSite{
				{File: siteStoreA, Line: 3, Func: "SqlClearAccountStop", Table: "accounts", Verb: "UPDATE", Columns: []string{"stopped_at"}},
				{File: siteMeterB, Line: 6, Func: "Grant", Table: "accounts", Verb: "UPDATE", Columns: []string{"stopped_at"}},
			},
		},
		{
			name: "cross package constant in a concatenation",
			srcs: map[string]string{
				siteStoreA: storeSrc(constQ("SqlSetX", "UPDATE accounts SET x = $2")),
				siteMeterB: "package meterstore\n\nimport \"meerkat/services/core/internal/infra/store\"\n\nfunc Set() {\n\texec(store.SqlSetX + \" WHERE id = $1\")\n}\n",
			},
			onlyFile: siteMeterB,
			want:     []writeSite{{File: siteMeterB, Func: "Set", Table: "accounts", Verb: "UPDATE", Columns: []string{"x"}}},
		},
		{
			name: "same line sites merge columns",
			srcs: map[string]string{siteStoreA: storeSrc(`func f() { use("UPDATE webhooks SET url = $2 WHERE id = $1", "UPDATE webhooks SET secret = $2 WHERE id = $1") }`)},
			want: []writeSite{{File: siteStoreA, Func: "f", Table: "webhooks", Verb: "UPDATE", Columns: []string{"secret", "url"}}},
		},
		{
			name: "fmt sprintf dynamic write",
			srcs: map[string]string{siteStoreA: storeSrc(`func PurgeAccountBatch() { q := fmt.Sprintf("DELETE FROM %s WHERE id = $1", tbl); use(q) }`)},
			want: []writeSite{{File: siteStoreA, Func: "PurgeAccountBatch", Verb: "DELETE", Dynamic: true}},
		},
		{
			name: "concatenated table name is dynamic",
			srcs: map[string]string{siteStoreA: storeSrc(`func f(tbl string) { use("UPDATE " + tbl + " SET x = 1") }`)},
			want: []writeSite{{File: siteStoreA, Func: "f", Verb: "UPDATE", Dynamic: true}},
		},
		{
			name: "cmd inline literal",
			srcs: map[string]string{"services/core/cmd/catalog-sync/main.go": "package main\n\nfunc upsertFeature() { exec(\"INSERT INTO features (key) VALUES ($1)\") }\n"},
			want: []writeSite{{File: "services/core/cmd/catalog-sync/main.go", Func: "upsertFeature", Table: "features", Verb: "INSERT"}},
		},
		{
			name: "update two columns",
			srcs: map[string]string{siteStoreA: storeSrc(constQ("q", "UPDATE webhooks SET url = $2, status = $3 WHERE id = $1"))},
			want: []writeSite{{File: siteStoreA, Func: "q", Table: "webhooks", Verb: "UPDATE", Columns: []string{"status", "url"}}},
		},
		{
			name: "upsert is one insert",
			srcs: map[string]string{siteStoreA: storeSrc(constQ("q", "INSERT INTO counters (id, n) VALUES ($1, 1) ON CONFLICT (id) DO UPDATE SET n = counters.n + 1"))},
			want: []writeSite{{File: siteStoreA, Func: "q", Table: "counters", Verb: "INSERT"}},
		},
		{
			name: "function local const",
			srcs: map[string]string{siteStoreA: storeSrc(`func f() { const q = "UPDATE team_invites SET accepted_by = $2 WHERE id = $1"; use(q) }`)},
			want: []writeSite{{File: siteStoreA, Func: "f", Table: "team_invites", Verb: "UPDATE", Columns: []string{"accepted_by"}}},
		},
		{
			name: "prose is not sql",
			srcs: map[string]string{siteStoreA: storeSrc(
				"func f() {",
				"\tlogger.Info(\"failed to update webhooks\")",
				"\t_ = fmt.Errorf(\"get webhook for update: %w\", err)",
				"\t// UPDATE webhooks SET x",
				"}",
			)},
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := scanWrites(parseOwnerSources(t, tc.srcs))
			var kept []writeSite
			for _, s := range got {
				if tc.onlyFile != "" && s.File != tc.onlyFile {
					continue
				}
				if !tc.keepLines {
					s.Line = 0
				}
				kept = append(kept, s)
			}
			if len(tc.want) == 0 {
				assert.Empty(t, kept)
				return
			}
			assert.Equal(t, tc.want, kept)
		})
	}
}

func testOwnerConfig() ownerConfig {
	return ownerConfig{
		Services: []string{"core", "meter", "edge"},
		Tables:   map[string]string{"accounts": "core", "api_keys": "edge"},
		Packages: map[string]string{
			"services/core/internal/infra/store":            "core",
			"services/core/internal/infra/store/meterstore": "meter",
			"services/core/internal/infra/store/edgestore":  "edge",
		},
		ColumnWrites: map[string]map[string][]string{"accounts": {"meter": {"stopped_at", "plan"}}},
	}
}

func TestCheckOwnerWrites(t *testing.T) {
	t.Parallel()
	const (
		storeFile = "services/core/internal/infra/store/a.go"
		meterFile = "services/core/internal/infra/store/meterstore/credit_ledger.go"
		edgeFile  = "services/core/internal/infra/store/edgestore/api_key.go"
		purgeFile = "services/core/internal/infra/store/x.go"
	)
	tests := []struct {
		name        string
		sites       []writeSite
		dynamic     map[string]string
		wantOwner   []string
		wantGrant   []string
		wantDynamic []string
		wantListing []string
		listingHas  []string
	}{
		{
			name:  "owner writes its table",
			sites: []writeSite{{File: storeFile, Line: 5, Table: "accounts", Verb: "UPDATE"}},
		},
		{
			name:      "another service writes a table",
			sites:     []writeSite{{File: edgeFile, Line: 138, Table: "accounts", Verb: "UPDATE"}},
			wantOwner: []string{edgeFile + ":138 accounts UPDATE edge (owner: core)"},
		},
		{
			name:       "granted columns pass",
			sites:      []writeSite{{File: meterFile, Line: 9, Table: "accounts", Verb: "UPDATE", Columns: []string{"plan", "stopped_at"}}},
			listingHas: []string{"accounts (owner: core): meter UPDATE [plan stopped_at]"},
		},
		{
			name:      "ungranted column fails",
			sites:     []writeSite{{File: meterFile, Line: 9, Table: "accounts", Verb: "UPDATE", Columns: []string{"plan", "name"}}},
			wantGrant: []string{meterFile + ":9 accounts UPDATE meter (owner: core) columns: name"},
		},
		{
			name:  "granted service may lock",
			sites: []writeSite{{File: meterFile, Line: 9, Table: "accounts", Verb: "FOR UPDATE"}},
		},
		{
			name:      "granted service may not insert",
			sites:     []writeSite{{File: meterFile, Line: 9, Table: "accounts", Verb: "INSERT"}},
			wantGrant: []string{meterFile + ":9 accounts INSERT meter (owner: core)"},
		},
		{
			name:      "directory without a packages entry",
			sites:     []writeSite{{File: "services/core/internal/foo/x.go", Line: 3, Table: "accounts", Verb: "UPDATE"}},
			wantOwner: []string{"services/core/internal/foo/x.go:3 accounts UPDATE none (owner: core)"},
		},
		{
			name:      "unknown table",
			sites:     []writeSite{{File: storeFile, Line: 4, Table: "victims", Verb: "UPDATE"}},
			wantOwner: []string{storeFile + ":4 victims UPDATE core (owner: none)"},
		},
		{
			name:        "undeclared dynamic write",
			sites:       []writeSite{{File: purgeFile, Line: 7, Func: "Purge", Verb: "DELETE", Dynamic: true}},
			wantDynamic: []string{purgeFile + ":7 ? DELETE core (owner: ?) dynamic write not in dynamic_writes"},
		},
		{
			name:        "declared dynamic write",
			sites:       []writeSite{{File: purgeFile, Line: 7, Func: "Purge", Verb: "DELETE", Dynamic: true}},
			dynamic:     map[string]string{purgeFile + "#Purge": "purges every owner"},
			wantListing: []string{"dynamic: " + purgeFile + "#Purge (core) DELETE"},
		},
		{
			name:        "stale dynamic entry",
			dynamic:     map[string]string{"k.go#F": "gone"},
			wantDynamic: []string{"k.go#F stale dynamic_writes entry"},
		},
		{
			name: "listing names every writer",
			sites: []writeSite{
				{File: storeFile, Line: 1, Table: "accounts", Verb: "INSERT"},
				{File: storeFile, Line: 2, Table: "accounts", Verb: "UPDATE", Columns: []string{"name"}},
				{File: storeFile, Line: 3, Table: "api_keys", Verb: "FOR UPDATE"},
				{File: meterFile, Line: 4, Table: "accounts", Verb: "UPDATE", Columns: []string{"plan"}},
			},
			wantListing: []string{
				"accounts (owner: core): core INSERT, UPDATE; meter UPDATE [plan]",
				"api_keys (owner: edge): core FOR UPDATE",
			},
			wantOwner: []string{storeFile + ":3 api_keys FOR UPDATE core (owner: edge)"},
		},
	}
	nilIfEmpty := func(s []string) []string {
		if len(s) == 0 {
			return nil
		}
		return s
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := testOwnerConfig()
			cfg.DynamicWrites = tc.dynamic
			got := checkOwnerWrites(tc.sites, cfg)
			assert.Equal(t, nilIfEmpty(tc.wantOwner), nilIfEmpty(got.Owner))
			assert.Equal(t, nilIfEmpty(tc.wantGrant), nilIfEmpty(got.Grant))
			assert.Equal(t, nilIfEmpty(tc.wantDynamic), nilIfEmpty(got.Dynamic))
			if tc.wantListing != nil {
				assert.Equal(t, tc.wantListing, got.Listing)
			}
			for _, line := range tc.listingHas {
				assert.Contains(t, got.Listing, line)
			}
		})
	}
}

func TestBadOwnerEntries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		files map[string]string
		cfg   ownerConfig
		want  []string
	}{
		{
			name:  "valid config",
			files: map[string]string{"a/x.go": "package a\n"},
			cfg: ownerConfig{
				Services:     []string{"core"},
				Tables:       map[string]string{"accounts": "core"},
				Packages:     map[string]string{"a": "core"},
				ColumnWrites: map[string]map[string][]string{"accounts": {"core": {"x"}}},
			},
		},
		{
			name: "missing directory",
			cfg:  ownerConfig{Services: []string{"core"}, Packages: map[string]string{"b": "core"}},
			want: []string{"packages b: no Go source"},
		},
		{
			name:  "directory with only tests",
			files: map[string]string{"c/x_test.go": "package c\n"},
			cfg:   ownerConfig{Services: []string{"core"}, Packages: map[string]string{"c": "core"}},
			want:  []string{"packages c: no Go source"},
		},
		{
			name:  "unknown package service",
			files: map[string]string{"a/x.go": "package a\n"},
			cfg:   ownerConfig{Services: []string{"core"}, Packages: map[string]string{"a": "billing"}},
			want:  []string{"packages a: unknown service billing"},
		},
		{
			name: "unknown grant service",
			cfg: ownerConfig{
				Services:     []string{"core"},
				Tables:       map[string]string{"accounts": "core"},
				ColumnWrites: map[string]map[string][]string{"accounts": {"billing": {"x"}}},
			},
			want: []string{"column_writes accounts: unknown service billing"},
		},
		{
			name: "unknown grant table",
			cfg: ownerConfig{
				Services:     []string{"core"},
				ColumnWrites: map[string]map[string][]string{"victims": {"core": {"x"}}},
			},
			want: []string{"column_writes victims: unknown table"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for rel, src := range tc.files {
				full := filepath.Join(dir, rel)
				require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
				require.NoError(t, os.WriteFile(full, []byte(src), 0o644))
			}
			got := badOwnerEntries(dir, tc.cfg)
			if len(tc.want) == 0 {
				assert.Empty(t, got)
				return
			}
			assert.Equal(t, tc.want, got)
		})
	}
}
