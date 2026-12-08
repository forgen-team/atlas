package httpapi

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/i18n"
)

// seoul is the time zone of the screen's words ("어제 23:10"); a server in a
// UTC container would otherwise show UTC.
var seoul = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Seoul"); err == nil {
		return loc
	}
	return time.FixedZone("KST", 9*60*60)
}()

var timeLayouts = []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"}

// parseTime reads a stored time (id.Now's UTC form, RFC 3339 or SQLite's).
func parseTime(s *string) (time.Time, bool) {
	if s == nil || *s == "" {
		return time.Time{}, false
	}
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, *s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// whenText says when, near now: "방금", "n분 전", "n시간 전" (same day),
// "어제 23:10", else "11/26".
func whenText(t, now time.Time) string {
	t, now = t.In(seoul), now.In(seoul)
	d := now.Sub(t)
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	sameDay := y1 == y2 && m1 == m2 && d1 == d2
	switch {
	case d < time.Minute && d > -time.Minute:
		return i18n.T("srv.today.when.now")
	case d > 0 && d < time.Hour:
		return i18n.T("srv.today.when.min", int(d/time.Minute))
	case sameDay && d > 0:
		return i18n.T("srv.today.when.hour", int(d/time.Hour))
	}
	yy, ym, yd := now.AddDate(0, 0, -1).Date()
	if y1 == yy && m1 == ym && d1 == yd {
		return i18n.T("srv.today.when.yesterday", t.Format("15:04"))
	}
	return shortDate(t)
}

func whenString(s string, now time.Time) string {
	t, ok := parseTime(&s)
	if !ok {
		return ""
	}
	return whenText(t, now)
}

func shortDate(t time.Time) string {
	t = t.In(seoul)
	return fmt.Sprintf("%d/%d", int(t.Month()), t.Day())
}

// withDate appends " 11/26" (the stored time's date) when it reads.
func withDate(s, stored string) string {
	t, ok := parseTime(&stored)
	if !ok {
		return s
	}
	return s + " " + shortDate(t)
}

// joinMeta joins the non-empty parts with " · ".
func joinMeta(parts ...string) string {
	out := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

// asOfText is the data's time: the newest collection, or now before any.
func asOfText(states []wsState, now time.Time) string {
	var last time.Time
	for _, s := range states {
		if s.lastAt.After(last) {
			last = s.lastAt
		}
	}
	if last.IsZero() {
		last = now
	}
	return isoTime(last)
}

func isoTime(t time.Time) string { return t.In(seoul).Format(time.RFC3339) }

// oneLine folds whitespace so a row stays one line.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
