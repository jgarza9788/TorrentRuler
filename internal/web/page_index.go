package web

import (
	"math"
	"sort"
	"strconv"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/engine"
)

const dashboardHours = 24

type upcomingRun struct {
	ruleID   int
	ruleName string
	at       int64 // UTC ticks
	dryRun   bool
}

type dashboardStats struct {
	matchesTotal, uniqueTorrents, appliedTotal int
	hourly                                     []hourBucket
}

type indexState struct {
	enabledInstances, totalInstances int
	enabledRules, totalRules         int
	instances                        []*domain.Instance
	recentRuns                       []*domain.RunRecord
	ruleNames                        map[int]string
	stats                            *dashboardStats // nil until OnGet ran
	runsLast24h, failedLast24h       int
	upcoming                         []upcomingRun
	now                              int64
}

// computeDashboardStats is DashboardStats.Compute.
func computeDashboardStats(runs []*domain.RunRecord, now int64) (dashboardStats, error) {
	currentHour := now - now%ticksPerHour
	firstHour := currentHour - (dashboardHours-1)*ticksPerHour
	var matched, applied [dashboardHours]int
	type key struct {
		id   int
		hash string
		null bool
	}
	unique := map[key]bool{}
	st := dashboardStats{}
	for _, run := range runs {
		bucket := int(math.Floor(float64(dotnet.Ticks(run.StartedAt)-firstHour) / float64(ticksPerHour)))
		if bucket < 0 || bucket >= dashboardHours {
			continue
		}
		matched[bucket] += run.MatchedCount
		applied[bucket] += run.ActionsExecutedCount
		st.matchesTotal += run.MatchedCount
		st.appliedTotal += run.ActionsExecutedCount
		if run.DetailsJSON == nil || domain.IsNullOrWhiteSpace(*run.DetailsJSON) {
			continue
		}
		list, _, err := readActionResults(*run.DetailsJSON)
		if err != nil {
			continue // JsonException: no details
		}
		for _, r := range list {
			if r == nil {
				return st, dotnet.NullReference()
			}
			k := key{id: r.InstanceID}
			if r.TorrentHash == nil {
				k.null = true
			} else {
				k.hash = *r.TorrentHash
			}
			unique[k] = true
		}
	}
	st.uniqueTorrents = len(unique)
	for i := 0; i < dashboardHours; i++ {
		st.hourly = append(st.hourly, hourBucket{hour: firstHour + int64(i)*ticksPerHour, matched: matched[i], applied: applied[i]})
	}
	return st, nil
}

func loadIndex(x *Ctx) (*indexState, error) {
	st := &indexState{now: nowTicks()}
	if _, err := x.S.Store.Settings(x.Ctx); err != nil {
		return nil, err
	}
	var err error
	if st.instances, err = x.S.Store.InstancesByName(x.Ctx); err != nil {
		return nil, err
	}
	for _, i := range st.instances {
		if i.Enabled {
			st.enabledInstances++
		}
	}
	st.totalInstances = len(st.instances)
	rules, err := x.S.Store.AllRules(x.Ctx)
	if err != nil {
		return nil, err
	}
	st.ruleNames = map[int]string{}
	for _, r := range rules {
		if r.Enabled {
			st.enabledRules++
		}
		st.ruleNames[r.ID] = r.Name
	}
	st.totalRules = len(rules)
	nowTime := ticksToTime(st.now)
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		at, err := engine.NextRunAt(r, nowTime)
		if err != nil {
			return nil, err
		}
		if at != nil {
			st.upcoming = append(st.upcoming, upcomingRun{r.ID, r.Name, dotnet.Ticks(*at), r.DryRun})
		}
	}
	sort.SliceStable(st.upcoming, func(i, j int) bool {
		a, b := st.upcoming[i], st.upcoming[j]
		if a.at != b.at {
			return a.at < b.at
		}
		return a.ruleName < b.ruleName
	})
	if len(st.upcoming) > 5 {
		st.upcoming = st.upcoming[:5]
	}
	if st.recentRuns, err = x.S.Store.LatestRuns(x.Ctx, 10); err != nil {
		return nil, err
	}
	since := st.now - dashboardHours*ticksPerHour
	all, err := x.S.Store.LatestRuns(x.Ctx, 5000)
	if err != nil {
		return nil, err
	}
	var window []*domain.RunRecord
	for _, r := range all {
		if dotnet.Ticks(r.StartedAt) >= since {
			window = append(window, r)
		}
	}
	stats, err := computeDashboardStats(window, st.now)
	if err != nil {
		return nil, err
	}
	st.stats = &stats
	st.runsLast24h = len(window)
	for _, r := range window {
		if r.Outcome == domain.RunFailed || r.Outcome == domain.RunPartialFailure {
			st.failedLast24h++
		}
	}
	return st, nil
}

func init() {
	registerPage(&pageDef{
		route: "/Index", segs: []string{"Index"},
		// A request no handler answers renders the page with OnGet's data unset.
		newState: func(x *Ctx) any { return &indexState{now: nowTicks()} },
		handlers: []handlerDef{
			{method: "GET", fn: func(x *Ctx, _ any) error {
				st, err := loadIndex(x)
				if err != nil {
					return err
				}
				return x.renderPage(pageByRoute("/Index"), st)
			}},
		},
	})
	pageRenderers["/Index"] = renderIndex
}

func itoa(i int) string { return strconv.Itoa(i) }

func renderIndex(x *Ctx, w *hw, sti any, v *view) {
	m := sti.(*indexState)
	v.title = "Dashboard"
	w.raw("\n\n<div class=\"row g-3 mb-4\">\n    <div class=\"col-6 col-xl-3\">\n        <a class=\"qf-card qf-stat qf-stat-link\" href=\"" + x.pageURL("/Instances/Index", "") + "\">\n")
	w.raw("            <div class=\"qf-stat-icon\"><i class=\"ti ti-plug-connected\" aria-hidden=\"true\"></i></div>\n            <div class=\"qf-stat-value\">")
	w.enc(itoa(m.enabledInstances))
	w.raw(" <span class=\"qf-stat-of\">of ")
	w.enc(itoa(m.totalInstances))
	w.raw("</span></div>\n            <div class=\"qf-stat-label\">instances enabled</div>\n        </a>\n    </div>\n    <div class=\"col-6 col-xl-3\">\n        <a class=\"qf-card qf-stat qf-stat-link\" href=\"" + x.pageURL("/Rules/Index", "") + "\">\n")
	w.raw("            <div class=\"qf-stat-icon\"><i class=\"ti ti-checklist\" aria-hidden=\"true\"></i></div>\n            <div class=\"qf-stat-value\">")
	w.enc(itoa(m.enabledRules))
	w.raw(" <span class=\"qf-stat-of\">of ")
	w.enc(itoa(m.totalRules))
	w.raw("</span></div>\n            <div class=\"qf-stat-label\">rules enabled</div>\n        </a>\n    </div>\n    <div class=\"col-6 col-xl-3\">\n")
	w.raw("        <a class=\"qf-card qf-stat qf-stat-link\" title=\"Matches add up across runs: a torrent matched by a rule that runs every 5 minutes counts once per run.\" href=\"" + x.pageURL("/History/Index", "") + "\">\n")
	w.raw("            <div class=\"qf-stat-icon\"><i class=\"ti ti-target\" aria-hidden=\"true\"></i></div>\n            <div class=\"qf-stat-value\">")
	w.enc(itoa(m.stats.uniqueTorrents))
	w.raw(" <span class=\"qf-stat-of\">torrents</span></div>\n            <div class=\"qf-stat-label\">matched in the last 24h</div>\n            <div class=\"qf-stat-sub\">")
	w.enc(itoa(m.stats.matchesTotal))
	w.raw(" matches across ")
	w.enc(itoa(m.runsLast24h))
	w.raw(" run(s)</div>\n        </a>\n    </div>\n    <div class=\"col-6 col-xl-3\">\n        <a class=\"qf-card qf-stat qf-stat-link\" href=\"" + x.pageURL("/History/Index", "") + "\">\n")
	w.raw("            <div class=\"qf-stat-icon\"><i class=\"ti ti-bolt\" aria-hidden=\"true\"></i></div>\n            <div class=\"qf-stat-value\">")
	w.enc(itoa(m.stats.appliedTotal))
	w.raw(" <span class=\"qf-stat-of\">actions</span></div>\n            <div class=\"qf-stat-label\">applied in the last 24h</div>\n            <div class=\"qf-stat-sub ")
	if m.failedLast24h > 0 {
		w.raw("text-danger")
	}
	w.raw("\">")
	w.enc(itoa(m.failedLast24h))
	w.raw(" failed run(s)</div>\n        </a>\n    </div>\n</div>\n\n")

	// Instances card
	w.raw("<div class=\"row g-3 mb-3\">\n    <div class=\"col-lg-5\">\n        <div class=\"qf-card h-100\">\n            <div class=\"qf-card-header\">\n                <h2>Instances</h2>\n")
	w.raw("                <a class=\"btn btn-sm btn-outline-primary qf-ico-btn\" href=\"" + x.pageURL("/Instances/Index", "") + "\"><i class=\"ti ti-settings\" aria-hidden=\"true\"></i>Manage</a>\n")
	w.raw("            </div>\n            <div class=\"qf-card-body p-0\">\n")
	if len(m.instances) == 0 {
		w.raw("                    ")
		w.emptyState("plug-connected", "No data sources yet",
			"Add a qBittorrent instance (and optionally media servers and history sources) to start writing rules.",
			sp("Add an instance"), sp(x.pageURL("/Instances/Edit", "")))
		w.raw("\n")
	} else {
		w.raw("                    <div class=\"qf-table-wrap\">\n                        <table class=\"table table-sm mb-0 align-middle\">\n                            <tbody>\n")
		for _, inst := range m.instances {
			if inst.Enabled {
				w.raw("                                <tr>\n")
			} else {
				w.raw("                                <tr class=\"qf-row-muted\">\n")
			}
			w.raw("                                    <td class=\"fw-medium\">\n                                        ")
			w.enc(inst.Name)
			w.raw("\n")
			if !inst.Enabled {
				w.raw("                                            <span class=\"qf-badge qf-badge-secondary ms-1\">off</span>\n")
			}
			w.raw("                                    </td>\n                                    <td class=\"text-secondary\">")
			w.enc(inst.SourceType.String())
			w.raw("</td>\n                                    <td>")
			w.instanceStatus(inst)
			w.raw("</td>\n                                </tr>\n")
		}
		w.raw("                            </tbody>\n                        </table>\n                    </div>\n")
	}
	w.raw("            </div>\n        </div>\n    </div>\n\n")

	// Recent runs card
	w.raw("    <div class=\"col-lg-7\">\n        <div class=\"qf-card h-100\">\n            <div class=\"qf-card-header\">\n                <h2>Recent runs</h2>\n")
	w.raw("                <a class=\"btn btn-sm btn-outline-primary qf-ico-btn\" href=\"" + x.pageURL("/History/Index", "") + "\"><i class=\"ti ti-history\" aria-hidden=\"true\"></i>Full history</a>\n")
	w.raw("            </div>\n            <div class=\"qf-card-body p-0\">\n")
	if len(m.recentRuns) == 0 {
		w.raw("                    ")
		w.emptyState("history", "No runs yet",
			"Rules run on their schedule; each run shows up here with what it matched and did.",
			sp("Create a rule"), sp(x.pageURL("/Rules/Edit", "")))
		w.raw("\n")
	} else {
		w.raw(`                    <div class="qf-table-wrap">
                        <table class="table table-sm mb-0 align-middle">
                            <thead>
                            <tr>
                                <th>Rule</th>
                                <th>Started</th>
                                <th>Outcome</th>
                                <th class="text-end">Matched</th>
                                <th class="text-end">Applied</th>
                                <th class="text-end">Failed</th>
                            </tr>
                            </thead>
                            <tbody>
`)
		for _, run := range m.recentRuns {
			switch {
			case run.ActionsFailedCount > 0 || run.Outcome == domain.RunFailed:
				w.raw("                                <tr class=\"qf-row-failed\">\n")
			case run.ActionsExecutedCount > 0:
				w.raw("                                <tr class=\"qf-row-applied\">\n")
			default:
				w.raw("                                <tr>\n")
			}
			w.raw("                                    <td>\n")
			if name, ok := m.ruleNames[run.RuleID]; ok {
				w.raw("                                            <a href=\"" + HtmlEncode(x.pageURL("/Rules/Edit", "", rv{"id", itoa(run.RuleID)})) + "\">")
				w.enc(name)
				w.raw("</a>\n")
			} else {
				w.raw("                                            <span class=\"text-secondary\">(deleted rule)</span>\n")
			}
			w.raw("                                    </td>\n                                    <td class=\"text-secondary\">")
			w.relativeTime(run.StartedAt)
			w.raw("</td>\n                                    <td>")
			w.statusBadge(run.Outcome)
			w.raw("</td>\n                                    <td class=\"text-end\">")
			w.enc(itoa(run.MatchedCount))
			w.raw("</td>\n                                    <td class=\"text-end ")
			if run.ActionsExecutedCount > 0 {
				w.raw("text-success fw-semibold")
			}
			w.raw("\">")
			w.enc(itoa(run.ActionsExecutedCount))
			w.raw("</td>\n                                    <td class=\"text-end ")
			if run.ActionsFailedCount > 0 {
				w.raw("text-danger fw-semibold")
			}
			w.raw("\">")
			w.enc(itoa(run.ActionsFailedCount))
			w.raw("</td>\n                                </tr>\n")
		}
		w.raw("                            </tbody>\n                        </table>\n                    </div>\n")
	}
	w.raw("            </div>\n        </div>\n    </div>\n</div>\n\n")

	// Activity + upcoming
	w.raw("<div class=\"row g-3\">\n    <div class=\"col-lg-7\">\n        <div class=\"qf-card h-100\">\n            <div class=\"qf-card-header\"><h2>Activity, last 24 hours</h2></div>\n            <div class=\"qf-card-body\">\n")
	if m.runsLast24h == 0 {
		w.raw("                    <p class=\"text-secondary mb-0\">No runs in the last 24 hours.</p>\n")
	} else {
		w.raw("                    ")
		w.sparkline(m.stats.hourly)
		w.raw("\n")
	}
	w.raw("            </div>\n        </div>\n    </div>\n    <div class=\"col-lg-5\">\n        <div class=\"qf-card h-100\">\n            <div class=\"qf-card-header\">\n                <h2>Next scheduled runs</h2>\n")
	w.raw("                <a class=\"btn btn-sm btn-outline-primary qf-ico-btn\" href=\"" + x.pageURL("/Rules/Index", "") + "\"><i class=\"ti ti-checklist\" aria-hidden=\"true\"></i>Rules</a>\n")
	w.raw("            </div>\n            <div class=\"qf-card-body p-0\">\n")
	if len(m.upcoming) == 0 {
		w.raw("                    ")
		w.emptyState("calendar-time", "Nothing scheduled",
			"Enabled rules with a valid schedule show their next run here.",
			sp("Create a rule"), sp(x.pageURL("/Rules/Edit", "")))
		w.raw("\n")
	} else {
		w.raw("                    <ul class=\"list-unstyled mb-0 qf-upcoming\">\n")
		for _, run := range m.upcoming {
			w.raw("                            <li>\n                                <a class=\"text-truncate\" href=\"" + HtmlEncode(x.pageURL("/Rules/Edit", "", rv{"id", itoa(run.ruleID)})) + "\">")
			w.enc(run.ruleName)
			w.raw("</a>\n")
			if run.dryRun {
				w.raw("                                    <span class=\"qf-badge qf-badge-secondary\">dry run</span>\n")
			}
			w.raw("                                <span class=\"ms-auto text-secondary text-nowrap\" title=\"")
			w.enc(dotnet.FormatDateTimeOffset(toLocal(ticksToTime(run.at)), "ddd MMM d, HH:mm"))
			w.raw("\">")
			w.enc(formatUntil(run.at, m.now))
			w.raw("</span>\n                            </li>\n")
		}
		w.raw("                    </ul>\n")
	}
	w.raw("            </div>\n        </div>\n    </div>\n</div>\n")
}
