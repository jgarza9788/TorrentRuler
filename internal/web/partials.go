package web

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/tzinfo"
)

const (
	ticksPerSecond = tzinfo.TicksPerSecond
	ticksPerMinute = tzinfo.TicksPerMinute
	ticksPerHour   = tzinfo.TicksPerHour
	ticksPerDay    = tzinfo.TicksPerDay
)

// toLocal is DateTimeOffset.ToLocalTime: the same instant at the local zone's offset.
func toLocal(t time.Time) time.Time {
	off := tzinfo.LocalOffsetFromUtc(dotnet.Ticks(t))
	return t.In(time.FixedZone("", int(off/ticksPerSecond)))
}

// nowTicks is DateTimeOffset.UtcNow in ticks, truncated to .NET's precision.
func nowTicks() int64 { return dotnet.Ticks(dotnet.UtcNow()) }

var byteUnits = []string{"B", "KB", "MB", "GB", "TB", "PB"}

// formatBytes is Format.Bytes.
func formatBytes(bytes int64) string {
	if bytes < 0 {
		return "—"
	}
	value := float64(bytes)
	unit := 0
	for value >= 1000 && unit < len(byteUnits)-1 {
		value /= 1000
		unit++
	}
	var text string
	switch {
	case unit == 0 || value >= 100:
		text = dotnet.FormatFixed(value, 0, 0)
	case value >= 10:
		text = dotnet.FormatFixed(value, 0, 1)
	default:
		text = dotnet.FormatFixed(value, 0, 2)
	}
	return text + " " + byteUnits[unit]
}

// formatUntil is Format.Until(when, now), both as UTC ticks.
func formatUntil(when, now int64) string {
	span := when - now
	switch {
	case span < 45*ticksPerSecond:
		return "now"
	case span < ticksPerHour:
		return "in " + strconv.Itoa(int(math.Ceil(float64(span)/float64(ticksPerMinute)-0.5))) + " min"
	case span < ticksPerDay:
		return "in " + strconv.Itoa(int(float64(span)/float64(ticksPerHour))) + " hr"
	}
	days := int(float64(span) / float64(ticksPerDay))
	s := "s"
	if days == 1 {
		s = ""
	}
	return "in " + strconv.Itoa(days) + " day" + s
}

// renderRelativeTime is _RelativeTime.cshtml.
func (w *hw) relativeTime(t time.Time) {
	local := toLocal(t)
	span := nowTicks() - dotnet.Ticks(t)
	if span < 0 {
		span = 0
	}
	var rel string
	switch {
	case span < 45*ticksPerSecond:
		rel = "just now"
	case span < 60*ticksPerMinute:
		rel = strconv.Itoa(int(float64(span)/float64(ticksPerMinute))) + " min ago"
	case span < 24*ticksPerHour:
		rel = strconv.Itoa(int(float64(span)/float64(ticksPerHour))) + " hr ago"
	case span < 7*ticksPerDay:
		days := int(float64(span) / float64(ticksPerDay))
		s := "s"
		if days == 1 {
			s = ""
		}
		rel = strconv.Itoa(days) + " day" + s + " ago"
	default:
		rel = dotnet.FormatDateTimeOffset(local, "MMM d, HH:mm")
	}
	abs := dotnet.FormatDateTimeOffset(local, "MMM d, HH:mm")
	w.raw(`<span class="text-nowrap" title="`)
	w.enc(abs)
	w.raw(`">`)
	w.enc(rel)
	w.raw("</span>\n")
}

// statusBadge is _StatusBadge.cshtml.
func (w *hw) statusBadge(o domain.RunOutcome) {
	cls, icon, label := "qf-badge-secondary", "ti-help-circle", o.String()
	switch o {
	case domain.RunSuccess:
		cls, icon, label = "qf-badge-success", "ti-circle-check", "Success"
	case domain.RunPartialFailure:
		cls, icon, label = "qf-badge-warning", "ti-alert-triangle", "Partial failure"
	case domain.RunFailed:
		cls, icon, label = "qf-badge-danger", "ti-circle-x", "Failed"
	case domain.RunSkipped:
		cls, icon, label = "qf-badge-secondary", "ti-circle-minus", "Skipped"
	}
	w.raw(`<span class="qf-badge `)
	w.enc(cls)
	w.raw(`"><i class="ti `)
	w.enc(icon)
	w.raw(`" aria-hidden="true"></i>`)
	w.enc(label)
	w.raw("</span>\n")
}

// emptyState is _EmptyState.cshtml (actionText/actionURL may be nil).
func (w *hw) emptyState(icon, title, text string, actionText, actionURL *string) {
	w.raw("\n<div class=\"qf-empty\">\n    <i class=\"ti ti-")
	w.enc(icon)
	w.raw(" qf-empty-icon\" aria-hidden=\"true\"></i>\n    <div class=\"qf-empty-title\">")
	w.enc(title)
	w.raw("</div>\n    <p class=\"qf-empty-text\">")
	w.enc(text)
	w.raw("</p>\n")
	if actionText != nil && actionURL != nil {
		w.raw("        <a href=\"")
		w.enc(*actionURL)
		w.raw("\" class=\"btn btn-primary btn-sm qf-ico-btn\"><i class=\"ti ti-plus\" aria-hidden=\"true\"></i>")
		w.enc(*actionText)
		w.raw("</a>\n")
	}
	w.raw("</div>\n")
}

func sp(s string) *string { return &s }

// instanceStatus is _InstanceStatus.cshtml.
func (w *hw) instanceStatus(i *domain.Instance) {
	dot, text := "qf-dot-unknown", "Never tested"
	if i.LastTestSucceeded != nil {
		if *i.LastTestSucceeded {
			ms := ""
			if i.LastTestLatencyMs != nil {
				ms = strconv.Itoa(*i.LastTestLatencyMs)
			}
			dot, text = "qf-dot-ok", "Connected · "+ms+" ms"
		} else {
			dot, text = "qf-dot-fail", "Failed"
		}
	}
	w.raw(`<span class="qf-conn-status" id="instance-status-`)
	w.enc(strconv.Itoa(i.ID))
	w.raw("\">\n    <span class=\"qf-dot ")
	w.enc(dot)
	w.raw("\" aria-hidden=\"true\"></span>\n    <span>")
	w.enc(text)
	w.raw("</span>\n")
	if i.LastTestedAt != nil {
		w.raw(`        <span class="text-secondary">· `)
		w.relativeTime(*i.LastTestedAt)
		w.raw("</span>\n")
	}
	if i.LastTestSucceeded != nil && !*i.LastTestSucceeded && i.LastTestMessage != nil && *i.LastTestMessage != "" {
		w.raw(`        <span class="d-block small text-danger qf-conn-error" title="`)
		w.enc(*i.LastTestMessage)
		w.raw(`">`)
		w.enc(*i.LastTestMessage)
		w.raw("</span>\n")
	}
	w.raw("</span>\n")
}

// hourBucket is HourBucket: the hour as UTC ticks.
type hourBucket struct {
	hour             int64
	matched, applied int
}

func ticksToTime(t int64) time.Time {
	const unixEpochTicks = 621355968000000000
	d := t - unixEpochTicks
	return time.Unix(d/ticksPerSecond, (d%ticksPerSecond)*100).UTC()
}

// sparkline is _Sparkline.cshtml.
func (w *hw) sparkline(model []hourBucket) {
	const width, height, pad = 600.0, 120.0, 6.0
	mx := 0
	for _, b := range model {
		mx = max(mx, b.matched, b.applied)
	}
	mx = max(1, mx)
	step := (width - 2*pad) / float64(max(1, len(model)-1))
	X := func(i int) float64 { return pad + float64(i)*step }
	Y := func(v int) float64 { return height - pad - (height-2*pad)*float64(v)/float64(mx) }
	points := func(pick func(hourBucket) int) string {
		parts := make([]string, len(model))
		for i, b := range model {
			parts[i] = dotnet.FormatFixed(X(i), 0, 1) + "," + dotnet.FormatFixed(Y(pick(b)), 0, 1)
		}
		return strings.Join(parts, " ")
	}
	hourLabel := func(t int64) string { return dotnet.FormatDateTimeOffset(toLocal(ticksToTime(t)), "HH:00") }
	w.raw("<figure class=\"qf-sparkline mb-0\">\n    <svg viewBox=\"0 0 600 120\" preserveAspectRatio=\"none\" role=\"img\"\n         aria-label=\"Matches and actions applied per hour over the last 24 hours. Peak ")
	w.enc(strconv.Itoa(mx))
	w.raw(" per hour.\">\n        <line x1=\"6\" x2=\"594\" y1=\"114\" y2=\"114\" class=\"qf-spark-axis\" />\n        <polyline points=\"")
	w.enc(points(func(b hourBucket) int { return b.matched }))
	w.raw("\" class=\"qf-spark-matched\" />\n        <polyline points=\"")
	w.enc(points(func(b hourBucket) int { return b.applied }))
	w.raw("\" class=\"qf-spark-applied\" />\n")
	for i, b := range model {
		w.raw(`            <rect x="`)
		w.enc(dotnet.FormatFixed(X(i)-step/2, 0, 1))
		w.raw(`" y="0" width="`)
		w.enc(dotnet.FormatFixed(step, 0, 1))
		w.raw("\" height=\"120\" class=\"qf-spark-hit\">\n                <title>")
		w.enc(hourLabel(b.hour))
		w.raw(": ")
		w.enc(strconv.Itoa(b.matched))
		w.raw(" matched, ")
		w.enc(strconv.Itoa(b.applied))
		w.raw(" applied</title>\n            </rect>\n")
	}
	w.raw("    </svg>\n    <figcaption class=\"d-flex justify-content-between small text-secondary mt-1\">\n        <span>")
	w.enc(hourLabel(model[0].hour))
	w.raw(`</span>
        <span class="d-flex gap-3">
            <span><span class="qf-legend qf-legend-matched" aria-hidden="true"></span>Matched</span>
            <span><span class="qf-legend qf-legend-applied" aria-hidden="true"></span>Applied</span>
        </span>
        <span>now</span>
    </figcaption>
</figure>
`)
}
