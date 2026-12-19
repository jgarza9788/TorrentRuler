package web

import (
	"strconv"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

func renderHistory(x *Ctx, w *hw, sti any, v *view) {
	st := sti.(*historyState)
	v.title = "Run history"
	w.raw("\n")
	w.raw("<button class=\"btn btn-sm btn-outline-secondary d-md-none w-100 mb-2 qf-ico-btn\"\n        type=\"button\" data-bs-toggle=\"collapse\" data-bs-target=\"#historyFilters\"\n        aria-expanded=\"false\" aria-controls=\"historyFilters\">\n    <i class=\"ti ti-filter\" aria-hidden=\"true\"></i>Filters\n</button>\n\n<div class=\"collapse d-md-block\" id=\"historyFilters\">\n    <div class=\"qf-card mb-3\">\n        <div class=\"qf-card-body\">\n            <form method=\"get\" class=\"row g-2 align-items-end\">\n                <div class=\"col-md-3\">\n                    <label class=\"form-label small mb-1\" for=\"historyRuleId\">Rule</label>\n                    <select id=\"historyRuleId\" name=\"RuleId\" class=\"form-select form-select-sm\">\n                        <option value=\"\">All rules</option>\n")
	for _, r := range st.allRules {
		w.raw("                            <option value=\"" + itoa(r.ID) + "\"")
		if st.ruleID != nil && *st.ruleID == r.ID {
			w.raw(" selected=\"selected\"")
		}
		w.raw(">" + HtmlEncode(r.Name) + "</option>\n")
	}
	w.raw("                    </select>\n                </div>\n                <div class=\"col-md-2\">\n                    <label class=\"form-label small mb-1\" for=\"historyOutcome\">Outcome</label>\n                    <select id=\"historyOutcome\" name=\"Outcome\" class=\"form-select form-select-sm\">\n                        <option value=\"\">Any</option>\n")
	for i, name := range domain.RunOutcomeNames {
		w.raw("                            <option value=\"" + name + "\"")
		if st.outcome != nil && int(*st.outcome) == i {
			w.raw(" selected=\"selected\"")
		}
		w.raw(">" + name + "</option>\n")
	}
	w.raw("                    </select>\n                </div>\n                <div class=\"col-md-4\">\n                    <span class=\"form-label small mb-1 d-block\" id=\"historyWhen\">When</span>\n                    <div class=\"d-flex flex-wrap gap-1 align-items-center\" role=\"group\" aria-labelledby=\"historyWhen\">\n")
	for _, r := range historyRanges {
		on := st.rng != nil && *st.rng == r.key
		cls, pressed := "btn-outline-secondary", "false"
		var val *string
		if on {
			cls, pressed = "btn-primary", "true"
		} else {
			val = sp(r.key)
		}
		var vals []rv
		for _, kv := range st.route("Range", val) {
			if kv.k != "From" && kv.k != "To" {
				vals = append(vals, kv)
			}
		}
		w.raw("                            <a class=\"btn btn-sm " + cls + "\" aria-pressed=\"" + pressed + "\" href=\"" + HtmlEncode(x.pageURL("/History/Index", "", vals...)) + "\">" + r.label + "</a>\n")
	}
	dateVal := func(t *int64) {
		if st.rng == nil && t != nil {
			w.raw("\n                               value=\"" + formatDateTicks(*t) + "\"")
		}
	}
	w.raw("                        <input id=\"historyFrom\" type=\"date\" name=\"From\" class=\"form-control form-control-sm w-auto\" aria-label=\"From date\"")
	dateVal(st.from)
	w.raw(" />\n")
	w.raw("                        <span class=\"text-secondary small\">to</span>\n")
	w.raw("                        <input id=\"historyTo\" type=\"date\" name=\"To\" class=\"form-control form-control-sm w-auto\" aria-label=\"To date\"")
	dateVal(st.to)
	w.raw(" />\n")
	w.raw("                    </div>\n                </div>\n                <div class=\"col-md-3 d-flex flex-wrap gap-3 align-items-center\">\n                    <div class=\"form-check mb-0\">\n")
	checked := func(b bool) string {
		if b {
			return " checked=\"checked\""
		}
		return ""
	}
	w.raw("                        <input class=\"form-check-input\" type=\"checkbox\" id=\"historyApplied\" name=\"AppliedOnly\" value=\"true\"" + checked(st.appliedOnly) + " />\n")
	w.raw("                        <label class=\"form-check-label small\" for=\"historyApplied\">Only runs with applied &gt; 0</label>\n                    </div>\n                    <div class=\"form-check mb-0\">\n")
	w.raw("                        <input class=\"form-check-input\" type=\"checkbox\" id=\"historyFailures\" name=\"FailuresOnly\" value=\"true\"" + checked(st.failuresOnly) + " />\n")
	w.raw("                        <label class=\"form-check-label small\" for=\"historyFailures\">Only failures</label>\n                    </div>\n                </div>\n                <div class=\"col-12 d-flex gap-2\">\n                    <button type=\"submit\" class=\"btn btn-sm btn-primary qf-ico-btn\"><i class=\"ti ti-filter\" aria-hidden=\"true\"></i>Apply filters</button>\n")
	if st.hasFilters() {
		w.raw("                        <a class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" href=\"" + HtmlEncode(x.pageURL("/History/Index", "")) + "\"><i class=\"ti ti-x\" aria-hidden=\"true\"></i>Clear</a>\n")
	}
	w.raw("                </div>\n            </form>\n        </div>\n    </div>\n</div>\n\n<div class=\"qf-card\">\n    <div class=\"qf-card-header\">\n        <h2>Runs</h2>\n        <span class=\"small text-secondary\">\n")
	if st.totalCount > 0 {
		w.raw("Showing " + itoa(st.firstIndex) + "–" + itoa(st.lastIndex) + " of " + itoa(st.totalCount))
	}
	w.raw("        </span>\n    </div>\n    <div class=\"qf-card-body p-0\">\n")
	if st.totalCount == 0 {
		if st.hasFilters() {
			w.raw("                <div class=\"qf-empty\">\n                    <i class=\"ti ti-filter-off qf-empty-icon\" aria-hidden=\"true\"></i>\n                    <div class=\"qf-empty-title\">No runs match these filters</div>\n")
			w.raw("                    <a class=\"btn btn-sm btn-outline-secondary\" href=\"" + HtmlEncode(x.pageURL("/History/Index", "")) + "\">Clear filters</a>\n")
			w.raw("                </div>\n")
		} else {
			w.raw("                ")
			w.emptyState("history", "No runs yet", "Rules run on their schedule, or right away with Run now on the Rules page.", sp("Go to rules"), sp(x.pageURL("/Rules/Index", "")))
			w.raw("\n")
		}
	} else {
		w.raw("            <div class=\"d-none d-md-block qf-table-wrap qf-sticky-head qf-history-scroll\">\n                <table class=\"table table-sm align-middle mb-0 qf-history-table\">\n                    <thead>\n                    <tr>\n                        <th class=\"qf-col-chevron\"><span class=\"visually-hidden\">Details</span></th>\n                        <th>Rule</th>\n                        <th>Started</th>\n                        <th>Duration</th>\n                        <th>Outcome</th>\n                        <th class=\"text-end\">Matched</th>\n                        <th class=\"text-end\">Applied</th>\n                        <th class=\"text-end d-none d-lg-table-cell\">Skipped</th>\n                        <th class=\"text-end\">Failed</th>\n                    </tr>\n                    </thead>\n                    <tbody>\n")
		for _, group := range st.groups {
			collapsed := len(group) > 1
			for i, run := range group {
				detailID := "details-" + strconv.FormatInt(run.ID, 10)
				cls := "qf-run-row"
				if i > 0 {
					cls += " d-none"
				}
				if collapsed {
					cls += " qf-group-" + strconv.FormatInt(group[0].ID, 10)
				}
				name := st.ruleName(run.RuleID)
				w.raw("                            <tr class=\"" + cls + "\"\n                                data-run-toggle=\"" + detailID + "\" role=\"button\" tabindex=\"0\" aria-expanded=\"false\" aria-controls=\"" + detailID + "\"\n                                aria-label=\"Details of the " + HtmlEncode(name) + " run started " + HtmlEncode(dotnet.FormatDateTimeOffset(toLocal(run.StartedAt), "MMM d HH:mm:ss")) + "\">\n")
				w.raw("                                <td class=\"qf-col-chevron\"><i class=\"ti ti-chevron-right qf-chevron\" aria-hidden=\"true\"></i></td>\n                                <td>\n")
				w.raw("                                    " + HtmlEncode(name) + "\n")
				if collapsed && i == 0 {
					w.raw("                                        <button type=\"button\" class=\"btn btn-sm btn-ghost-secondary py-0 ms-1 qf-group-toggle\" data-group=\"qf-group-" + strconv.FormatInt(group[0].ID, 10) + "\"\n                                                aria-expanded=\"false\" aria-label=\"Show " + itoa(len(group)-1) + " more similar runs\">×" + itoa(len(group)) + " similar</button>\n")
				}
				w.raw("                                </td>\n")
				w.raw("                                <td class=\"text-secondary\">")
				w.relativeTime(run.StartedAt)
				w.raw("</td>\n")
				w.raw("                                <td>\n                                    <div class=\"qf-duration\">\n")
				w.raw("                                        <span class=\"qf-duration-bar\" style=\"width: " + dotnet.FormatFixed(st.barPercent(run), 0, 1) + "%\"></span>\n")
				w.raw("                                        <span class=\"qf-duration-text\">" + HtmlEncode(historyDuration(run)) + "</span>\n")
				w.raw("                                    </div>\n                                </td>\n                                <td>\n")
				w.raw("                                    ")
				w.statusBadge(run.Outcome)
				w.raw("\n")
				if run.WasDryRun {
					w.raw("                                        <span class=\"qf-badge qf-badge-secondary ms-1\">dry run</span>\n")
				}
				w.raw("                                </td>\n")
				appliedCls, failedCls := "", ""
				if run.ActionsExecutedCount > 0 {
					appliedCls = "text-success fw-semibold"
				}
				if run.ActionsFailedCount > 0 {
					failedCls = "text-danger fw-semibold"
				}
				w.raw("                                <td class=\"text-end\">" + itoa(run.MatchedCount) + "</td>\n")
				w.raw("                                <td class=\"text-end " + appliedCls + "\">" + itoa(run.ActionsExecutedCount) + "</td>\n")
				w.raw("                                <td class=\"text-end d-none d-lg-table-cell\">" + itoa(run.ActionsSkippedCount) + "</td>\n")
				w.raw("                                <td class=\"text-end " + failedCls + "\">" + itoa(run.ActionsFailedCount) + "</td>\n")
				w.raw("                            </tr>\n")
				w.raw("                            <tr class=\"qf-detail-row d-none\" id=\"" + detailID + "\">\n                                <td colspan=\"9\" class=\"qf-detail-panel\">")
				if err := w.runDetails(run); err != nil {
					panic(err)
				}
				w.raw("</td>\n")
				w.raw("                            </tr>\n")
			}
		}
		w.raw("                    </tbody>\n                </table>\n            </div>\n")
		w.raw("            <div class=\"d-md-none qf-row-card-list\">\n")
		for _, group := range st.groups {
			for _, run := range group {
				detailID := "details-mobile-" + strconv.FormatInt(run.ID, 10)
				w.raw("                <div class=\"qf-row-card\">\n                    <div class=\"qf-row-card-top\">\n")
				w.raw("                        <span class=\"qf-row-card-title flex-grow-1\">" + HtmlEncode(st.ruleName(run.RuleID)) + "</span>\n                        ")
				w.statusBadge(run.Outcome)
				w.raw("\n")
				w.raw("                    </div>\n                    <dl class=\"qf-row-card-meta\">\n")
				w.raw("                        <dt>Started</dt><dd>")
				w.relativeTime(run.StartedAt)
				w.raw("</dd>\n")
				w.raw("                        <dt>Duration</dt><dd>" + HtmlEncode(historyDuration(run)) + "</dd>\n")
				w.raw("                        <dt>Matched</dt><dd>" + itoa(run.MatchedCount) + "</dd>\n")
				w.raw("                        <dt>Applied</dt><dd>" + itoa(run.ActionsExecutedCount) + "</dd>\n")
				failedCls := ""
				if run.ActionsFailedCount > 0 {
					failedCls = "text-danger fw-semibold"
				}
				w.raw("                        <dt>Failed</dt><dd class=\"" + failedCls + "\">" + itoa(run.ActionsFailedCount) + "</dd>\n")
				w.raw("                    </dl>\n                    <button class=\"btn btn-sm btn-outline-secondary w-100 mt-2 qf-ico-btn justify-content-center\" type=\"button\"\n")
				w.raw("                            data-bs-toggle=\"collapse\" data-bs-target=\"#" + detailID + "\" aria-expanded=\"false\" aria-controls=\"" + detailID + "\">\n")
				w.raw("                        <i class=\"ti ti-chevron-down\" aria-hidden=\"true\"></i>Details\n                    </button>\n")
				w.raw("                    <div class=\"collapse mt-2\" id=\"" + detailID + "\">\n                        <div class=\"qf-detail-panel\">")
				if err := w.runDetails(run); err != nil {
					panic(err)
				}
				w.raw("</div>\n")
				w.raw("                    </div>\n                </div>\n")
			}
		}
		w.raw("            </div>\n")
		if st.totalPages() > 1 {
			first := max(1, st.pageNumber-3)
			last := min(st.totalPages(), st.pageNumber+3)
			pn := func(p int) string {
				return HtmlEncode(x.pageURL("/History/Index", "", st.route("PageNumber", sp(itoa(p)))...))
			}
			dis := func(b bool, s string) string {
				if b {
					return s
				}
				return ""
			}
			w.raw("                <nav class=\"p-3 d-flex flex-wrap align-items-center gap-2\" aria-label=\"History pages\">\n                    <ul class=\"pagination pagination-sm mb-0\">\n")
			w.raw("                        <li class=\"page-item " + dis(st.pageNumber == 1, "disabled") + "\">\n")
			w.raw("                            <a class=\"page-link\" aria-label=\"Previous page\" href=\"" + pn(st.pageNumber-1) + "\">‹</a>\n")
			w.raw("                        </li>\n")
			for p := first; p <= last; p++ {
				w.raw("                            <li class=\"page-item " + dis(p == st.pageNumber, "active") + "\">\n")
				w.raw("                                <a class=\"page-link\"")
				if p == st.pageNumber {
					w.raw(" aria-current=\"page\"")
				}
				w.raw(" href=\"" + pn(p) + "\">" + itoa(p) + "</a>\n")
				w.raw("                            </li>\n")
			}
			w.raw("                        <li class=\"page-item " + dis(st.pageNumber == st.totalPages(), "disabled") + "\">\n")
			w.raw("                            <a class=\"page-link\" aria-label=\"Next page\" href=\"" + pn(st.pageNumber+1) + "\">›</a>\n")
			w.raw("                        </li>\n")
			w.raw("                    </ul>\n")
			w.raw("                    <span class=\"small text-secondary\">Page " + itoa(st.pageNumber) + " of " + itoa(st.totalPages()) + "</span>\n")
			w.raw("                </nav>\n")
		}
	}
	w.raw("    </div>\n</div>\n\n")
	v.scripts = "\n    <script>\n        // Whole-row disclosure: click, Enter or Space on a run row toggles its details row.\n        (function () {\n            function toggle(row) {\n                var detail = document.getElementById(row.getAttribute('data-run-toggle'));\n                if (!detail) return;\n                var open = detail.classList.toggle('d-none') === false;\n                row.setAttribute('aria-expanded', open ? 'true' : 'false');\n                row.classList.toggle('qf-open', open);\n            }\n            document.addEventListener('click', function (e) {\n                var groupBtn = e.target.closest('.qf-group-toggle');\n                if (groupBtn) {\n                    var show = groupBtn.getAttribute('aria-expanded') !== 'true';\n                    document.querySelectorAll('tr.' + groupBtn.getAttribute('data-group')).forEach(function (r, i) {\n                        if (i === 0) return; // the group's first run is always shown\n                        r.classList.toggle('d-none', !show);\n                        if (!show) { // hiding a run also hides its open details\n                            var d = document.getElementById(r.getAttribute('data-run-toggle'));\n                            if (d) d.classList.add('d-none');\n                        }\n                    });\n                    groupBtn.setAttribute('aria-expanded', show ? 'true' : 'false');\n                    return;\n                }\n                var row = e.target.closest('tr[data-run-toggle]');\n                if (row && !e.target.closest('a, button, input')) toggle(row);\n            });\n            document.addEventListener('keydown', function (e) {\n                var row = e.target.closest && e.target.closest('tr[data-run-toggle]');\n                if (row && e.target === row && (e.key === 'Enter' || e.key === ' ')) {\n                    e.preventDefault();\n                    toggle(row);\n                }\n            });\n        })();\n    </script>\n"
}
