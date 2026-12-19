package web

import (
	"encoding/base64"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/engine"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
	"github.com/jgarza9788/torrentruler/internal/snapshot"
)

// ---- Sandbox/Index ----

const (
	sandboxMaxRows = 1000
	sandboxTimeout = 15 * time.Second
)

var sbSQL = &field{name: "Sql", typ: ftString}

type sandboxColumn struct{ name, typ string }

type sandboxTable struct {
	name     string
	rowCount int
	columns  []sandboxColumn
}

type sandboxState struct {
	sql            *string
	tables         []sandboxTable
	columns        []string
	rows           [][]any
	truncated      bool
	err            *string
	elapsedMs      int64
	ran            bool
	tablesDeferred bool
}

func init() {
	registerPage(&pageDef{
		route: "/Sandbox/Index", segs: []string{"Sandbox", "Index"},
		newState: func(x *Ctx) any {
			st := &sandboxState{sql: sp("SELECT * FROM qbittorrent LIMIT 20")}
			if x.R.Method != "GET" && x.R.Method != "HEAD" {
				// [BindProperty] string Sql
				b := x.newBinder()
				key := b.modelName("Sql")
				_, provided := b.vp.values(key)
				if v := b.bindSimple(key, sbSQL); v.set {
					if v.isNil {
						st.sql = nil
					} else {
						s := v.s
						st.sql = &s
					}
				}
				// A top-level node that wasn't bound is validated as null, under its field name.
				var value any
				if st.sql != nil && provided {
					value = *st.sql
				}
				if !provided {
					key = "Sql"
				}
				b.validateField(key, sbSQL, value, []*field{sbSQL}, nil)
			}
			return st
		},
		handlers: []handlerDef{
			{method: "GET", fn: sandboxGet},
			{method: "POST", fn: sandboxPost},
		},
	})
	pageRenderers["/Sandbox/Index"] = renderSandbox
}

func sandboxGet(x *Ctx, sti any) error {
	st := sti.(*sandboxState)
	if sql := x.newBinder().bindParamString("sql"); sql != nil && !domain.IsNullOrWhiteSpace(*sql) {
		st.sql = sql
	}
	// Building the snapshot refreshes every source over the network, so a plain page load must
	// not do it; the tables list fills in when a query is run.
	st.tablesDeferred = true
	return x.renderPage(pageByRoute("/Sandbox/Index"), st)
}

func sandboxPost(x *Ctx, sti any) error {
	st := sti.(*sandboxState)
	if err := st.run(x); err != nil {
		var msg string
		if dotnet.IsA(err, "OperationCanceledException") && x.Ctx.Err() == nil {
			msg = "Query timed out after 15 seconds."
		} else {
			msg = err.Error()
		}
		st.err = &msg
	}
	return x.renderPage(pageByRoute("/Sandbox/Index"), st)
}

// run is IndexModel.RunAsync(execute: true); every failure comes back as the error (the C#
// catches all exceptions).
func (st *sandboxState) run(x *Ctx) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = recoveredError(r)
		}
	}()
	snap, err := x.S.Svc.NewRunner().BuildSandboxSnapshot(x.Ctx)
	if err != nil {
		return err
	}
	defer snap.Close()
	conn, err := snap.OpenReadOnly(x.Ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	queryAll := func(q string) ([][]any, error) {
		r, err := snapshot.Query(conn, q)
		if err != nil {
			return nil, err
		}
		defer r.Close()
		var out [][]any
		for {
			ok, err := r.Next()
			if err != nil {
				return nil, err
			}
			if !ok {
				return out, nil
			}
			v, err := r.Values()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
	}
	getString := func(v any) (string, error) {
		switch s := v.(type) {
		case string:
			return s, nil
		case []byte:
			return dotnet.DecodeUTF8(s, false), nil
		case int64:
			return strconv.FormatInt(s, 10), nil
		case float64:
			return dotnet.DoubleToString(s), nil
		}
		return "", dotnet.NewException("InvalidCastException", "Unable to cast object of type 'System.DBNull' to type 'System.String'.")
	}
	nameRows, err := queryAll("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		return err
	}
	for _, nr := range nameRows {
		name, err := getString(nr[0])
		if err != nil {
			return err
		}
		colRows, err := queryAll("SELECT name, type FROM pragma_table_info('" + strings.ReplaceAll(name, "'", "''") + "')")
		if err != nil {
			return err
		}
		cols := []sandboxColumn{}
		for _, cr := range colRows {
			n, err := getString(cr[0])
			if err != nil {
				return err
			}
			t, err := getString(cr[1])
			if err != nil {
				return err
			}
			cols = append(cols, sandboxColumn{n, t})
		}
		cnt, err := queryAll(`SELECT COUNT(*) FROM "` + name + `"`)
		if err != nil {
			return err
		}
		n, _ := cnt[0][0].(int64)
		st.tables = append(st.tables, sandboxTable{name: name, rowCount: int(int32(n)), columns: cols})
	}

	st.ran = true
	sql := strings.TrimRight(domain.Trim(strOrEmpty(st.sql)), ";")
	if shapeErr := engine.SqlGuardCheck(sql, true); shapeErr != "" {
		st.err = &shapeErr
		return nil
	}
	dl := snapshot.Deadline{Ctx: x.Ctx, At: time.Now().Add(sandboxTimeout)}
	start := time.Now()
	if dl.Cancelled() { // ExecuteReaderAsync(token)
		return dotnet.NewException("OperationCanceledException", snapshot.OperationCanceledMessage)
	}
	r, err := snapshot.Query(conn, sql)
	if err != nil {
		return err
	}
	defer r.Close()
	st.columns = append(st.columns, r.Columns()...)
	for {
		if dl.Cancelled() { // ReadAsync(token)
			return dotnet.NewException("OperationCanceledException", snapshot.OperationCanceledMessage)
		}
		ok, err := r.Next()
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		if len(st.rows) >= sandboxMaxRows {
			st.truncated = true
			break
		}
		vals, err := r.Values()
		if err != nil {
			return err
		}
		st.rows = append(st.rows, vals)
	}
	st.elapsedMs = time.Since(start).Milliseconds()
	return nil
}

// jsonValue writes a reader value as JsonSerializer does for object: numbers, strings, Base64
// for blobs, null.
func jsonValue(w *jsonx.Writer, v any) {
	switch t := v.(type) {
	case nil:
		w.Null()
	case int64:
		w.Int(t)
	case float64:
		if math.IsInf(t, 0) || math.IsNaN(t) {
			panic(dotnet.NewException("ArgumentException", ".NET number values such as positive and negative infinity cannot be written as valid JSON. To make it work when using 'JsonSerializer', consider specifying 'JsonNumberHandling.AllowNamedFloatingPointLiterals' (see https://docs.microsoft.com/dotnet/api/system.text.json.serialization.jsonnumberhandling)."))
		}
		w.Double(t)
	case string:
		w.Str(t)
	case []byte:
		w.Str(base64.StdEncoding.EncodeToString(t))
	}
}

func (st *sandboxState) dataJSON() string {
	w := jsonx.NewWriter(false)
	w.StartObject()
	w.Key("columns")
	w.StartArray()
	for _, c := range st.columns {
		w.Str(c)
	}
	w.EndArray()
	w.Key("rows")
	w.StartArray()
	for _, row := range st.rows {
		w.StartArray()
		for _, v := range row {
			jsonValue(w, v)
		}
		w.EndArray()
	}
	w.EndArray()
	w.EndObject()
	return w.String()
}

// hintsJSON is the editor's completion list: tables, distinct column names, then helpers.
func (st *sandboxState) hintsJSON() string {
	w := jsonx.NewWriter(false)
	hint := func(text, kind, detail string) {
		w.StartObject()
		w.Key("text")
		w.Str(text)
		w.Key("kind")
		w.Str(kind)
		w.Key("detail")
		w.Str(detail)
		w.EndObject()
	}
	w.StartArray()
	for _, t := range st.tables {
		hint(t.name, "table", itoa(t.rowCount)+" rows")
	}
	seen := map[string]bool{}
	for _, t := range st.tables {
		for _, c := range t.columns {
			if !seen[c.name] {
				seen[c.name] = true
				hint(c.name, "field", "")
			}
		}
	}
	for _, h := range engine.Helpers {
		name, _, _ := strings.Cut(h.Signature, "(")
		hint(name+"(", "helper", h.Signature)
	}
	w.EndArray()
	return w.String()
}

// Pages/Sandbox/Index.cshtml
func renderSandbox(x *Ctx, w *hw, sti any, v *view) {
	st := sti.(*sandboxState)
	v.title = "SQL sandbox"
	w.raw("\n<div class=\"d-flex flex-wrap justify-content-between align-items-center gap-2 mb-3\">\n" +
		"    <h1 class=\"h4 mb-0\">SQL sandbox</h1>\n" +
		"    <span class=\"text-secondary small\">Read-only, against the current snapshot.</span>\n" +
		"</div>\n\n<div class=\"row g-3\">\n    <div class=\"col-lg-3 qf-sandbox-side\">\n        <div class=\"qf-card\">\n            <div class=\"qf-card-body\">\n" +
		"                <h2 class=\"h6\">Tables</h2>\n" +
		"                <p class=\"small text-secondary mb-2\">Click a table to query it, a column to insert it.</p>\n")
	if st.tablesDeferred {
		w.raw("                    <p class=\"small text-secondary\">Tables load when you run a query, so this page opens without contacting your sources.</p>\n")
	}
	for _, t := range st.tables {
		name := HtmlEncode(t.name)
		w.raw("                    <details class=\"qf-table-tree mb-1\">\n                        <summary>\n" +
			"                            <span class=\"qf-tree-name\">" + name + "</span> <span class=\"text-secondary small\">(" + itoa(t.rowCount) + ")</span>\n" +
			"                            <button type=\"button\" class=\"btn btn-sm btn-ghost-primary py-0 px-1 ms-1\" data-insert-query=\"SELECT * FROM " + name + " LIMIT 50\"\n" +
			"                                    aria-label=\"Query " + name + "\" title=\"SELECT * FROM " + name + " LIMIT 50\"><i class=\"ti ti-player-play\" aria-hidden=\"true\"></i></button>\n" +
			"                        </summary>\n                        <ul class=\"list-unstyled small ps-3 mb-1\">\n")
		for _, c := range t.columns {
			cn := HtmlEncode(c.name)
			w.raw("                                <li>\n" +
				"                                    <button type=\"button\" class=\"btn btn-link p-0 text-start text-decoration-none qf-col-btn\" data-insert=\"" + cn + "\"\n" +
				"                                            aria-label=\"Insert column " + cn + "\">\n" +
				"                                        <code>" + cn + "</code> <span class=\"text-secondary\">" + HtmlEncode(dotnet.ToLowerInvariant(c.typ)) + "</span>\n" +
				"                                    </button>\n                                </li>\n")
		}
		w.raw("                        </ul>\n                    </details>\n")
	}
	w.raw("            </div>\n        </div>\n        <div class=\"qf-card mt-3\">\n            <div class=\"qf-card-body\">\n" +
		"                <h2 class=\"h6\">Helper functions</h2>\n" +
		"                <div class=\"text-secondary small mb-2\">Click one to insert it into the query.</div>\n")
	for _, h := range engine.Helpers {
		sig := HtmlEncode(h.Signature)
		w.raw("                    <button type=\"button\" class=\"btn btn-link p-0 text-start d-block text-decoration-none mb-2 qf-helper-btn\"\n" +
			"                            data-insert=\"" + sig + "\" title=\"Insert into the query\">\n" +
			"                        <code>" + sig + "</code>\n" +
			"                        <span class=\"d-block small text-secondary\">" + HtmlEncode(h.Description) + "</span>\n" +
			"                    </button>\n")
	}
	w.raw("            </div>\n        </div>\n    </div>\n\n    <div class=\"col-lg-9 qf-sandbox-main\">\n        ")
	w.form([]attr{sa("method", "post"), sa("id", "sandboxForm")}, "", func() {
		w.raw("\n            <label for=\"Sql\" class=\"visually-hidden\">SQL query</label>\n            ")
		var value any
		if st.sql != nil {
			value = *st.sql
		}
		w.textarea(fieldRef{name: "Sql", f: sbSQL, value: value, group: []*field{sbSQL}}, []attr{sa("class", "form-control font-monospace mb-2"), sa("rows", "8"), sa("spellcheck", "false"),
			sa("onkeydown", "if ((event.ctrlKey || event.metaKey) && event.key === 'Enter') { this.form.requestSubmit(); }")})
		w.raw("\n            <div class=\"d-flex flex-wrap gap-2 align-items-center mt-2\">\n" +
			"                <button type=\"submit\" class=\"btn btn-primary btn-sm qf-ico-btn\"><i class=\"ti ti-player-play\" aria-hidden=\"true\"></i>Run (Ctrl+Enter)</button>\n" +
			"                <button type=\"button\" class=\"btn btn-outline-secondary btn-sm qf-ico-btn\" id=\"useAsRule\"\n" +
			"                        title=\"Start a new rule with this query as its condition\"><i class=\"ti ti-filter-plus\" aria-hidden=\"true\"></i>Use as rule</button>\n\n" +
			"                <div class=\"dropdown\">\n" +
			"                    <button type=\"button\" class=\"btn btn-outline-secondary btn-sm qf-ico-btn dropdown-toggle\" data-bs-toggle=\"dropdown\" aria-expanded=\"false\">\n" +
			"                        <i class=\"ti ti-history\" aria-hidden=\"true\"></i>History\n" +
			"                    </button>\n" +
			"                    <ul class=\"dropdown-menu qf-sql-menu\" id=\"sqlHistoryMenu\"></ul>\n" +
			"                </div>\n" +
			"                <div class=\"dropdown\">\n" +
			"                    <button type=\"button\" class=\"btn btn-outline-secondary btn-sm qf-ico-btn dropdown-toggle\" data-bs-toggle=\"dropdown\" aria-expanded=\"false\">\n" +
			"                        <i class=\"ti ti-bookmark\" aria-hidden=\"true\"></i>Snippets\n" +
			"                    </button>\n" +
			"                    <ul class=\"dropdown-menu qf-sql-menu\" id=\"sqlSnippetMenu\"></ul>\n" +
			"                </div>\n" +
			"            </div>\n" +
			"            <div class=\"form-text\">A rule's query must return <code>instance_id</code> and <code>torrent_hash</code>. Ctrl+Space completes table, column and helper names.</div>\n        ")
	})
	w.raw("\n\n")
	if st.err != nil {
		w.raw("            <div class=\"alert alert-danger mt-3 qf-cell-wrap\" id=\"sandboxError\" role=\"alert\">" + HtmlEncode(*st.err) + "</div>\n")
	} else if st.ran {
		trunc := ""
		if st.truncated {
			trunc = " — truncated to " + itoa(sandboxMaxRows)
		}
		w.raw("            <div class=\"qf-card mt-3\">\n" +
			"                <div class=\"qf-card-header flex-wrap gap-2 qf-results-header\">\n" +
			"                    <span class=\"small text-secondary\">\n" +
			"                        " + itoa(len(st.rows)) + " row(s) in " + strconv.FormatInt(st.elapsedMs, 10) + " ms" + HtmlEncode(trunc) + "\n" +
			"                    </span>\n" +
			"                    <div class=\"d-flex flex-wrap gap-2\">\n" +
			"                        <div class=\"dropdown\">\n" +
			"                            <button type=\"button\" class=\"btn btn-sm btn-outline-secondary qf-ico-btn dropdown-toggle\" data-bs-toggle=\"dropdown\"\n" +
			"                                    data-bs-auto-close=\"outside\" aria-expanded=\"false\"><i class=\"ti ti-columns\" aria-hidden=\"true\"></i>Columns</button>\n" +
			"                            <div class=\"dropdown-menu dropdown-menu-end p-2\" id=\"resultColumnsMenu\"></div>\n" +
			"                        </div>\n" +
			"                        <button type=\"button\" class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" id=\"exportCsv\"><i class=\"ti ti-file-type-csv\" aria-hidden=\"true\"></i>CSV</button>\n" +
			"                        <button type=\"button\" class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" id=\"exportJson\"><i class=\"ti ti-braces\" aria-hidden=\"true\"></i>JSON</button>\n" +
			"                    </div>\n" +
			"                </div>\n" +
			"                <div class=\"qf-results-scroll\" id=\"sandboxResults\"></div>\n" +
			"            </div>\n" +
			"            <script type=\"application/json\" id=\"sandboxData\">" + st.dataJSON() + "</script>\n")
	}
	w.raw("    </div>\n</div>\n\n<script type=\"application/json\" id=\"sandboxHints\">" + st.hintsJSON() + "</script>\n\n")
	a := x.S.assets
	sc := "\n"
	for _, css := range []string{"~/lib/codemirror/lib/codemirror.min.css", "~/lib/codemirror/theme/material-darker.min.css", "~/lib/codemirror/addon/hint/show-hint.min.css"} {
		sc += "    <link rel=\"stylesheet\" href=\"" + a.url(css) + "\" />\n"
	}
	for _, js := range []string{"~/lib/codemirror/lib/codemirror.min.js", "~/lib/codemirror/mode/sql/sql.min.js", "~/lib/codemirror/addon/edit/matchbrackets.min.js",
		"~/lib/codemirror/addon/hint/show-hint.min.js", "~/js/sql-editor.js", "~/js/sandbox.js"} {
		sc += "    <script src=\"" + a.url(js) + "\"></script>\n"
	}
	v.scripts = sc
}
