package llm

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrLimit: the provider's account hit its usage limit (a weekly or daily
// cap). Asking again does not help until the limit resets, so it is not
// retried; LimitError tells when it resets when the provider said so.
var ErrLimit = errors.New("llm: usage limit reached")

// LimitError is a usage limit with, when the provider's text named it, the
// time it resets.
type LimitError struct {
	Resets time.Time // zero: not said
	Text   string    // the provider's text, for the log
}

func (e *LimitError) Error() string { return ErrLimit.Error() + ": " + e.Text }

// Unwrap makes errors.Is(err, ErrLimit) true.
func (e *LimitError) Unwrap() error { return ErrLimit }

// limitWords find a usage limit in a provider's error text: "You've hit your
// weekly limit · resets 12pm (UTC)", "usage limit reached", "5-hour limit",
// "You have reached your specified API usage limits" (the Messages API).
var limitWords = regexp.MustCompile(`(?i)\b(?:weekly|daily|monthly|session|usage|hourly|\d+-hour)\s+limits?\b|\bhit your (?:\w+ )?limits?\b`)

// resetWords read the reset time: "resets 12pm (UTC)", "resets 3:30pm
// (Asia/Seoul)", "resets Dec 16, 9am (America/Los_Angeles)".
var resetWords = regexp.MustCompile(`(?i)\bresets?\s+(?:at\s+)?(?:([a-z]{3})[a-z]*\.?\s+(\d{1,2}),?\s+(?:at\s+)?)?(\d{1,2})(?::(\d{2}))?\s*(am|pm)\s*\(([^)]+)\)`)

// limitError is the LimitError of a provider's error text, or nil when the
// text is not a usage limit. now places a reset given without a date.
func limitError(text string, now time.Time) error {
	if !limitWords.MatchString(text) {
		return nil
	}
	e := &LimitError{Text: truncateRunes(text, 300)} // the whole text is read, the log keeps the start
	if t, ok := parseReset(text, now); ok {
		e.Resets = t
	}
	return e
}

// parseReset is the next reset the text names: a time alone is the next
// time it comes (today or tomorrow), a date with a time that date (this year,
// or the next when it is already long past). A date the month does not have
// ("Feb 30") or a dated time already gone (earlier today) is no reset time:
// the line then says to try again after the limit lifts.
func parseReset(text string, now time.Time) (time.Time, bool) {
	m := resetWords.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, false
	}
	loc, err := zone(strings.TrimSpace(m[6]))
	if err != nil {
		return time.Time{}, false
	}
	hour, _ := strconv.Atoi(m[3])
	minute := 0
	if m[4] != "" {
		minute, _ = strconv.Atoi(m[4])
	}
	if hour < 1 || hour > 12 || minute > 59 {
		return time.Time{}, false
	}
	hour %= 12
	if strings.EqualFold(m[5], "pm") {
		hour += 12
	}
	local := now.In(loc)
	if m[1] != "" {
		month, ok := months[strings.ToLower(m[1])]
		day, _ := strconv.Atoi(m[2])
		if !ok || day < 1 || day > 31 {
			return time.Time{}, false
		}
		year := local.Year()
		if t := time.Date(year, month, day, hour, minute, 0, 0, loc); t.Before(local.Add(-24 * time.Hour)) {
			year++ // "Jan 2" read on Dec 30 is next year's
		}
		t := time.Date(year, month, day, hour, minute, 0, 0, loc)
		if t.Month() != month || t.Day() != day || !t.After(local) {
			return time.Time{}, false
		}
		return t, true
	}
	t := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc)
	if !t.After(local) {
		t = t.AddDate(0, 0, 1)
	}
	return t, true
}

var months = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}

func zone(name string) (*time.Location, error) {
	switch strings.ToUpper(name) {
	case "UTC", "GMT", "Z":
		return time.UTC, nil
	case "KST":
		return kst, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("zone %q: %w", name, err)
	}
	return loc, nil
}

// kst is Korea's time (no daylight saving), the time the screen line names.
var kst = time.FixedZone("KST", 9*60*60)
