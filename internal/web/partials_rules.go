package web

import (
	"strconv"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/engine"
)

// sampleValueString is object.ToString() of a value SqliteDataReader.GetValue returned.
func sampleValueString(v any) string {
	switch t := v.(type) {
	case nil:
		return "NULL"
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return dotnet.DoubleToString(t)
	case string:
		return t
	case []byte:
		return "System.Byte[]"
	}
	return ""
}

// schedulePreview is Pages/Rules/_SchedulePreview.cshtml.
func (w *hw) schedulePreview(errMsg, description *string, nextRuns []string) {
	if errMsg != nil {
		w.raw(`    <div class="text-danger small"><i class="ti ti-alert-circle" aria-hidden="true"></i> `)
		w.enc(*errMsg)
		w.raw("</div>\n")
		return
	}
	w.raw(`    <div class="small"><i class="ti ti-calendar-time text-secondary" aria-hidden="true"></i> <strong>`)
	w.enc(strOrEmpty(description))
	w.raw("</strong></div>\n")
	w.raw(`    <ol class="qf-next-runs small text-secondary mb-0">` + "\n")
	for _, r := range nextRuns {
		w.raw("            <li>")
		w.enc(r)
		w.raw("</li>\n")
	}
	w.raw("    </ol>\n")
}

// querySampleTable is Pages/Rules/_QuerySampleTable.cshtml.
func (w *hw) querySampleTable(p *engine.AdvancedSQLPreview) {
	w.raw("\n")
	if len(p.SampleRows) > 0 {
		w.raw(`    <div class="qf-table-wrap mt-2 qf-query-sample">` + "\n")
		w.raw(`        <table class="table table-sm table-striped font-monospace small mb-0">` + "\n")
		w.raw("            <thead><tr>")
		for _, c := range p.Columns {
			w.raw(" <th>")
			w.enc(c)
			w.raw("</th> ")
		}
		w.raw("</tr></thead>\n")
		w.raw("            <tbody>\n")
		for _, row := range p.SampleRows {
			w.raw("                <tr>")
			for _, v := range row {
				w.raw(" <td>")
				w.enc(sampleValueString(v))
				w.raw("</td> ")
			}
			w.raw("</tr>\n")
		}
		w.raw("            </tbody>\n")
		w.raw("        </table>\n")
		w.raw("    </div>\n")
		if p.PairCount > len(p.SampleRows) {
			w.raw(`        <div class="form-text">First ` + strconv.Itoa(len(p.SampleRows)) + " row(s) of the query.</div>\n")
		}
	}
}

// advancedSQLPreview is Pages/Rules/_AdvancedSqlPreview.cshtml.
func (w *hw) advancedSQLPreview(p *engine.AdvancedSQLPreview) {
	w.raw("\n")
	if !p.IsValid {
		w.raw(`    <div class="alert alert-danger py-2 px-3 mb-0" role="alert">` + "\n")
		w.raw(`        <i class="ti ti-alert-circle" aria-hidden="true"></i>` + "\n")
		w.raw(`        <span style="white-space: pre-wrap; word-break: break-word;">`)
		w.enc(strOrEmpty(p.Error))
		w.raw("</span>\n")
		w.raw("    </div>\n")
		return
	}
	w.raw(`    <div class="d-flex flex-wrap align-items-center gap-2" role="status">` + "\n")
	w.raw(`        <span class="qf-badge qf-badge-success"><i class="ti ti-check" aria-hidden="true"></i>Valid</span>` + "\n")
	w.raw(`        <span class="small">` + strconv.Itoa(p.PairCount) + " torrent(s) match right now.</span>\n")
	w.raw("    </div>\n")
	if p.UnknownPairCount > 0 {
		w.raw(`        <div class="alert alert-warning py-2 px-3 mt-2 mb-0 small">` + "\n")
		w.raw(`            <i class="ti ti-alert-triangle" aria-hidden="true"></i>` + "\n")
		w.raw("            " + strconv.Itoa(p.UnknownPairCount) + " returned pair(s) don't match any torrent in qBittorrent; the rule will skip them.\n")
		w.raw("        </div>\n")
	}
	w.raw("    ")
	w.querySampleTable(p)
	w.raw("\n")
}

// dryRunResult is Pages/Rules/_DryRunResult.cshtml.
func (w *hw) dryRunResult(m *engine.RulePreview) {
	w.raw("\n")
	if !m.Ok {
		w.raw(`    <div class="alert alert-danger py-2 px-3 mb-0">` + "\n")
		w.raw("        <strong>Dry run failed.</strong>\n")
		w.raw(`        <div class="small mt-1" style="white-space: pre-wrap; word-break: break-word;">`)
		w.enc(strOrEmpty(m.Error))
		w.raw("</div>\n")
		w.raw("    </div>\n")
		return
	}
	n := strconv.Itoa
	w.raw(`    <div class="qf-card">` + "\n")
	w.raw(`        <div class="qf-card-body">` + "\n")
	w.raw(`            <div class="d-flex align-items-center gap-2 mb-2">` + "\n")
	cls := "qf-badge-secondary"
	if m.MatchedCount > 0 {
		cls = "qf-badge-success"
	}
	w.raw(`                <span class="qf-badge ` + cls + `">` + "\n")
	w.raw(`                    <span class="qf-badge-dot"></span>` + n(m.MatchedCount) + " matched\n")
	w.raw("                </span>\n")
	w.raw(`                <span class="small text-secondary">of ` + n(m.TorrentsInSnapshot) + " torrent(s) in the current snapshot</span>\n")
	w.raw("            </div>\n\n")
	switch {
	case len(m.Actions) == 0:
		w.raw(`                <div class="small text-secondary">No actions configured — this rule wouldn't change anything.</div>` + "\n")
	case m.MatchedCount == 0:
		w.raw(`                <div class="small text-secondary">Nothing matched, so no actions would run.</div>` + "\n")
	default:
		w.raw(`                <ul class="list-unstyled mb-0 small">` + "\n")
		for _, line := range m.Actions {
			w.raw(`                        <li class="mb-1">` + "\n")
			w.raw(`                            <span class="fw-medium">`)
			w.enc(line.Description)
			w.raw("</span>\n")
			w.raw("                            &mdash;\n")
			w.raw(`                            <span class="text-success">` + n(line.WouldChange) + " would change</span>")
			if line.AlreadyMatching > 0 {
				w.raw("\n" + `                                <span class="text-secondary">, ` + n(line.AlreadyMatching) + " already match</span>\n")
			}
			if line.Failed > 0 {
				w.raw("\n" + `                                <span class="text-danger">, ` + n(line.Failed) + " could not be read</span>\n")
			}
			w.raw("\n                        </li>\n")
		}
		w.raw("                </ul>\n")
	}
	w.raw("\n")
	if q := m.Query; q != nil && q.IsValid && len(q.SampleRows) > 0 {
		w.raw(`                <div class="small text-secondary mt-2">What the query returns (all columns):</div>` + "\n")
		w.raw("                ")
		w.querySampleTable(q)
		w.raw("\n")
	}
	w.raw("\n")
	w.raw(`            <div class="form-text mt-2">Preview only — nothing was changed.</div>` + "\n\n")
	if len(m.SampleMatches) > 0 {
		w.raw(`                <h3 class="h6 mt-3 mb-2">Matched torrents` + "\n")
		w.raw(`                    <span class="text-secondary fw-normal">`)
		if m.MatchedCount > len(m.SampleMatches) {
			w.raw("(showing " + n(len(m.SampleMatches)) + " of " + n(m.MatchedCount) + ")")
		} else {
			w.raw("(" + n(m.MatchedCount) + ")")
		}
		w.raw("</span>\n")
		w.raw("                </h3>\n")
		w.raw(`                <div class="qf-table-wrap qf-dry-run-table">` + "\n")
		w.raw(`                    <table class="table table-sm align-middle mb-0">` + "\n")
		w.raw(`                        <thead><tr><th>Name</th><th>Instance</th><th class="text-end">Size</th><th>Tags</th></tr></thead>` + "\n")
		w.raw("                        <tbody>\n")
		for _, t := range m.SampleMatches {
			w.raw("                            <tr>\n")
			w.raw(`                                <td class="qf-cell-wrap" title="`)
			w.enc(t.Hash)
			w.raw(`">`)
			w.enc(t.Name)
			w.raw("</td>\n")
			w.raw(`                                <td class="text-secondary">`)
			w.enc(t.InstanceName)
			w.raw("</td>\n")
			w.raw(`                                <td class="text-end text-nowrap">`)
			w.enc(formatBytes(t.SizeBytes))
			w.raw("</td>\n")
			w.raw("                                <td>")
			for _, tag := range t.Tags {
				w.raw(` <span class="qf-badge qf-badge-secondary me-1">`)
				w.enc(tag)
				w.raw("</span> ")
			}
			w.raw("</td>\n")
			w.raw("                            </tr>\n")
		}
		w.raw("                        </tbody>\n")
		w.raw("                    </table>\n")
		w.raw("                </div>\n")
	}
	w.raw("        </div>\n")
	w.raw("    </div>\n")
}
