package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

// Frequencies of a schedule, and its limits.
const (
	FreqDaily   = "daily"
	FreqWeekly  = "weekly"
	FreqMonthly = "monthly"

	MaxScheduleInterval = 99
	MaxScheduleTimes    = 24
)

// Schedule is when a recurring series occurs: a subset of iCalendar RRULE (RFC 5545), in a
// time zone. See DESIGN.md, "Recurring todos", for the rules.
type Schedule struct {
	Freq      string    `json:"freq"`
	Interval  int       `json:"interval"`
	Weekdays  []string  `json:"weekdays,omitempty"`
	MonthDays []int     `json:"month_days,omitempty"`
	MonthNth  *MonthNth `json:"month_nth,omitempty"`
	Times     []string  `json:"times"`
	Timezone  string    `json:"timezone"`
	Start     string    `json:"start"`
	Until     string    `json:"until,omitempty"`
}

// MonthNth is the Nth (1..4, or -1 for the last) weekday of a month.
type MonthNth struct {
	Ordinal int    `json:"ordinal"`
	Weekday string `json:"weekday"`
}

var scheduleWeekdays = [...]string{"MO", "TU", "WE", "TH", "FR", "SA", "SU"}

func scheduleWeekdayIndex(code string) int {
	for i, weekday := range scheduleWeekdays {
		if code == weekday {
			return i
		}
	}
	return -1
}

// NormalizeSchedule owns its lists so normalization cannot change a caller's stored schedule.
// today is an instant, rather than a date, because the default Start belongs to the chosen zone.
func NormalizeSchedule(s Schedule, defaultTZ string, today time.Time) (Schedule, error) {
	switch s.Freq {
	case FreqDaily, FreqWeekly, FreqMonthly:
	default:
		return Schedule{}, badRequest("schedule.freq: use daily, weekly or monthly")
	}
	if s.Interval == 0 {
		s.Interval = 1
	}
	if s.Interval < 1 || s.Interval > MaxScheduleInterval {
		return Schedule{}, badRequest("schedule.interval: use a number from 1 to 99")
	}
	if s.Freq != FreqWeekly && len(s.Weekdays) > 0 {
		return Schedule{}, badRequest("schedule.weekdays: only allowed with weekly")
	}
	if s.Freq == FreqWeekly && len(s.Weekdays) == 0 {
		return Schedule{}, badRequest("schedule.weekdays: choose at least one weekday")
	}
	var weekdays []string
	seenWeekdays := [7]bool{}
	for _, weekday := range s.Weekdays {
		i := scheduleWeekdayIndex(weekday)
		if i < 0 {
			return Schedule{}, badRequest("schedule.weekdays: use uppercase MO, TU, WE, TH, FR, SA or SU")
		}
		seenWeekdays[i] = true
	}
	for i, seen := range seenWeekdays {
		if seen {
			weekdays = append(weekdays, scheduleWeekdays[i])
		}
	}
	s.Weekdays = weekdays
	if s.Freq != FreqMonthly {
		if len(s.MonthDays) > 0 {
			return Schedule{}, badRequest("schedule.month_days: only allowed with monthly")
		}
		if s.MonthNth != nil {
			return Schedule{}, badRequest("schedule.month_nth: only allowed with monthly")
		}
	} else {
		if len(s.MonthDays) == 0 && s.MonthNth == nil {
			return Schedule{}, badRequest("schedule.month_days: choose month_days or month_nth")
		}
		if len(s.MonthDays) > 0 && s.MonthNth != nil {
			return Schedule{}, badRequest("schedule.month_nth: choose either month_days or month_nth, not both")
		}
	}
	seenDays := map[int]bool{}
	var monthDays []int
	for _, day := range s.MonthDays {
		if day != -1 && (day < 1 || day > 31) {
			return Schedule{}, badRequest("schedule.month_days: use 1 to 31, or -1 for the last day")
		}
		if !seenDays[day] {
			monthDays = append(monthDays, day)
			seenDays[day] = true
		}
	}
	sort.Slice(monthDays, func(i, j int) bool {
		if monthDays[i] == -1 {
			return false
		}
		if monthDays[j] == -1 {
			return true
		}
		return monthDays[i] < monthDays[j]
	})
	s.MonthDays = monthDays
	if s.MonthNth != nil {
		nth := *s.MonthNth
		if nth.Ordinal != -1 && (nth.Ordinal < 1 || nth.Ordinal > 4) {
			return Schedule{}, badRequest("schedule.month_nth.ordinal: use 1 to 4, or -1 for last")
		}
		if scheduleWeekdayIndex(nth.Weekday) < 0 {
			return Schedule{}, badRequest("schedule.month_nth.weekday: use uppercase MO, TU, WE, TH, FR, SA or SU")
		}
		s.MonthNth = &nth
	}
	if len(s.Times) < 1 || len(s.Times) > MaxScheduleTimes {
		return Schedule{}, badRequest("schedule.times: supply 1 to 24 times")
	}
	var times []string
	seenTimes := map[string]bool{}
	for _, clock := range s.Times {
		if !validScheduleTime(clock) {
			return Schedule{}, badRequest("schedule.times: use HH:MM, from 00:00 to 23:59")
		}
		if !seenTimes[clock] {
			times = append(times, clock)
			seenTimes[clock] = true
		}
	}
	sort.Strings(times)
	s.Times = times
	if s.Timezone == "" {
		// The default comes from the user's profile, not from the request: one this server
		// cannot load is no reason to refuse the request.
		s.Timezone = "UTC"
		if _, err := time.LoadLocation(defaultTZ); err == nil && defaultTZ != "" && defaultTZ != "Local" {
			s.Timezone = defaultTZ
		}
	}
	loc, err := time.LoadLocation(s.Timezone)
	// "Local" is whatever zone the server process runs in: a schedule must not move when the
	// plugin moves to another host.
	if err != nil || s.Timezone == "Local" {
		return Schedule{}, badRequest("schedule.timezone: use a loadable IANA time zone")
	}
	if s.Start == "" {
		s.Start = today.In(loc).Format(time.DateOnly)
	}
	start, err := parseScheduleDate(s.Start)
	if err != nil {
		return Schedule{}, badRequest("schedule.start: use a valid YYYY-MM-DD date")
	}
	if s.Until != "" {
		until, dateErr := parseScheduleDate(s.Until)
		if dateErr != nil {
			return Schedule{}, badRequest("schedule.until: use a valid YYYY-MM-DD date")
		}
		if until.Before(start) {
			return Schedule{}, badRequest("schedule.until: must not be before schedule.start")
		}
	}
	return s, nil
}

func validScheduleTime(clock string) bool {
	if len(clock) != 5 || clock[2] != ':' {
		return false
	}
	for _, i := range [...]int{0, 1, 3, 4} {
		if clock[i] < '0' || clock[i] > '9' {
			return false
		}
	}
	return clock[:2] <= "23" && clock[3:] <= "59"
}

func parseScheduleDate(value string) (time.Time, error) {
	date, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return time.Time{}, err
	}
	if len(value) != 10 || date.Format(time.DateOnly) != value {
		return time.Time{}, fmt.Errorf("invalid date %q", value)
	}
	return date, nil
}

// Recurrence keeps civil dates in UTC solely for calendar arithmetic: a local midnight can
// itself be skipped, and elapsed hours between local midnights need not be a multiple of 24.
type Recurrence struct {
	schedule Schedule
	loc      *time.Location
	start    time.Time
	until    time.Time
	minutes  []int
	weekdays [7]bool
}

// NewRecurrence validates stored data before using it in bounded calendar searches. Defaults
// belong at creation time; silently supplying them here would change a corrupt stored series.
func NewRecurrence(s Schedule) (*Recurrence, error) {
	if s.Interval == 0 {
		return nil, badRequest("schedule.interval: stored schedule must have an interval")
	}
	if s.Timezone == "" {
		return nil, badRequest("schedule.timezone: stored schedule must have a time zone")
	}
	if s.Start == "" {
		return nil, badRequest("schedule.start: stored schedule must have a start date")
	}
	normalized, err := NormalizeSchedule(s, "", time.Time{})
	if err != nil {
		return nil, err
	}
	r := &Recurrence{schedule: normalized}
	r.loc, _ = time.LoadLocation(normalized.Timezone)
	r.start, _ = parseScheduleDate(normalized.Start)
	if normalized.Until != "" {
		r.until, _ = parseScheduleDate(normalized.Until)
	}
	for _, weekday := range normalized.Weekdays {
		r.weekdays[scheduleWeekdayIndex(weekday)] = true
	}
	for _, clock := range normalized.Times {
		hour, _ := strconv.Atoi(clock[:2])
		minute, _ := strconv.Atoi(clock[3:])
		r.minutes = append(r.minutes, hour*60+minute)
	}
	return r, nil
}

func scheduleCivilDate(t time.Time) time.Time {
	year, month, day := t.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func (r *Recurrence) matches(day time.Time) bool {
	if day.Before(r.start) || (r.schedule.Until != "" && day.After(r.until)) {
		return false
	}
	days := (day.Unix() - r.start.Unix()) / 86400
	switch r.schedule.Freq {
	case FreqDaily:
		return days%int64(r.schedule.Interval) == 0
	case FreqWeekly:
		weekday := (int(day.Weekday()) + 6) % 7
		startWeekday := (int(r.start.Weekday()) + 6) % 7
		weeks := (days + int64(startWeekday) - int64(weekday)) / 7
		return r.weekdays[weekday] && weeks%int64(r.schedule.Interval) == 0
	case FreqMonthly:
		months := (day.Year()-r.start.Year())*12 + int(day.Month()) - int(r.start.Month())
		if months%r.schedule.Interval != 0 {
			return false
		}
		last := time.Date(day.Year(), day.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
		if nth := r.schedule.MonthNth; nth != nil {
			if (int(day.Weekday())+6)%7 != scheduleWeekdayIndex(nth.Weekday) {
				return false
			}
			if nth.Ordinal == -1 {
				return day.Day()+7 > last
			}
			return (day.Day()-1)/7+1 == nth.Ordinal
		}
		for _, date := range r.schedule.MonthDays {
			if day.Day() == date || (date == -1 && day.Day() == last) {
				return true
			}
		}
	}
	return false
}

// scheduleWallTime resolves a wall clock without time.Date's choice of DST side. Trying every
// adjacent zone interval finds both overlap instants; the smallest is the first occurrence.
// In a forward gap, interpreting the wall clock with the old offset moves it by the gap size.
func scheduleWallTime(day time.Time, hour, minute, second int, loc *time.Location) (time.Time, bool) {
	wall := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, second, 0, time.UTC)
	var first, shifted time.Time
	found, inGap := false, false
	// IANA offsets and date-line gaps fit within a day. Three days on either side also
	// cover the transition bordering a skipped date. ZoneBounds jumps between transitions.
	cursor, limit := wall.Add(-72*time.Hour), wall.Add(72*time.Hour)
	for interval := 0; interval < 32 && !cursor.After(limit); interval++ {
		local := cursor.In(loc)
		_, offset := local.Zone()
		candidate := wall.Add(-time.Duration(offset) * time.Second)
		actual := candidate.In(loc)
		if actual.Year() == wall.Year() && actual.Month() == wall.Month() && actual.Day() == wall.Day() &&
			actual.Hour() == hour && actual.Minute() == minute && actual.Second() == second {
			if !found || candidate.Before(first) {
				first = candidate
				found = true
			}
		}
		_, end := local.ZoneBounds()
		if end.IsZero() || end.After(limit) {
			break
		}
		_, nextOffset := end.In(loc).Zone()
		if nextOffset > offset {
			gapStart := end.UTC().Add(time.Duration(offset) * time.Second)
			gapEnd := end.UTC().Add(time.Duration(nextOffset) * time.Second)
			if !wall.Before(gapStart) && wall.Before(gapEnd) {
				shifted = candidate
				inGap = true
			}
		}
		if !end.After(cursor) {
			break
		}
		cursor = end
	}
	if found {
		return first.In(loc), true
	}
	if inGap {
		return shifted.In(loc), true
	}
	return time.Time{}, false
}

// NextAfter excludes t so handling an occurrence cannot schedule the same instant again.
func (r *Recurrence) NextAfter(t time.Time) (time.Time, bool) {
	return r.search(t, 1, false)
}

// LatestAtOrBefore searches from t backwards so scheduler catch-up costs no more after years
// of downtime than after a minute. until also lets an expired series skip straight to its end.
func (r *Recurrence) LatestAtOrBefore(t time.Time) (time.Time, bool) {
	return r.search(t, -1, true)
}

func (r *Recurrence) search(t time.Time, direction int, inclusive bool) (time.Time, bool) {
	// A gap can move a requested time into the next civil day. Include neighboring dates
	// even when the query is already beyond Until, which bounds requested dates, not instants.
	day := scheduleCivilDate(t.In(r.loc)).AddDate(0, 0, -2*direction)
	if direction > 0 && day.Before(r.start) {
		day = r.start
	}
	if direction < 0 && r.schedule.Until != "" && day.After(r.until) {
		day = r.until
	}
	bound := r.schedule.Interval + 8
	switch r.schedule.Freq {
	case FreqWeekly:
		bound = 7*r.schedule.Interval + 14
	case FreqMonthly:
		// Twelve eligible months cover skipped dates, including annual February 29 across
		// a non-leap century (eight years). Permanently impossible rules also terminate.
		bound = 12*r.schedule.Interval*31 + 14
	}
	var best time.Time
	found := false
	remaining := -1
	for searched := 0; searched < bound; searched++ {
		if (direction > 0 && r.schedule.Until != "" && day.After(r.until)) ||
			(direction < 0 && day.Before(r.start)) {
			break
		}
		if r.matches(day) {
			for _, minutes := range r.minutes {
				candidate, ok := scheduleWallTime(day, minutes/60, minutes%60, 0, r.loc)
				if !ok {
					continue
				}
				eligible := candidate.After(t)
				if direction < 0 {
					eligible = candidate.Before(t)
				}
				if inclusive && candidate.Equal(t) {
					eligible = true
				}
				if eligible && (!found || (direction > 0 && candidate.Before(best)) || (direction < 0 && candidate.After(best))) {
					best = candidate
					found = true
					if remaining < 0 {
						remaining = 4
					}
				}
			}
		}
		// Resolve all times, then neighboring dates: a gap may reorder times or make two
		// requested times coincide. The public API enumerates distinct chronological instants.
		if remaining == 0 {
			break
		}
		if remaining > 0 {
			remaining--
		}
		day = day.AddDate(0, 0, direction)
	}
	return best, found
}

// Upcoming includes from without subtracting a nanosecond, so exact boundaries need no
// precision assumptions. Its loop is bounded by n even for a schedule with no future dates.
func (r *Recurrence) Upcoming(from time.Time, n int) []time.Time {
	result := make([]time.Time, 0, max(0, min(n, MaxScheduleTimes)))
	for i := 0; i < n; i++ {
		next, ok := r.search(from, 1, i == 0)
		if !ok {
			break
		}
		result = append(result, next)
		from = next
	}
	return result
}

// RRule is informational: grouping hours by minute avoids inventing a Cartesian product of
// times. Occurrences use the calendar engine above, including its explicit DST policy.
func (s Schedule) RRule() string {
	r, err := NewRecurrence(s)
	if err != nil {
		return ""
	}
	s = r.schedule
	start := strings.ReplaceAll(s.Start, "-", "") + "T" + strings.ReplaceAll(s.Times[0], ":", "") + "00"
	lines := []string{"DTSTART;TZID=" + s.Timezone + ":" + start}
	base := "FREQ=" + strings.ToUpper(s.Freq) + ";INTERVAL=" + strconv.Itoa(s.Interval)
	switch s.Freq {
	case FreqWeekly:
		// RFC 5545 defaults WKST to Monday, matching the schedule's week anchor.
		base += ";BYDAY=" + strings.Join(s.Weekdays, ",")
	case FreqMonthly:
		if s.MonthNth != nil {
			base += ";BYDAY=" + strconv.Itoa(s.MonthNth.Ordinal) + s.MonthNth.Weekday
		} else {
			days := make([]string, 0, len(s.MonthDays))
			for _, day := range s.MonthDays {
				days = append(days, strconv.Itoa(day))
			}
			base += ";BYMONTHDAY=" + strings.Join(days, ",")
		}
	}
	until := ""
	if s.Until != "" {
		last, ok := scheduleWallTime(r.until, 23, 59, 59, r.loc)
		if !ok {
			return ""
		}
		until = ";UNTIL=" + last.UTC().Format("20060102T150405Z")
	}
	var byMinute [60][]string
	for _, minutes := range r.minutes {
		byMinute[minutes%60] = append(byMinute[minutes%60], strconv.Itoa(minutes/60))
	}
	for minute, hours := range byMinute {
		if len(hours) > 0 {
			lines = append(lines, "RRULE:"+base+";BYHOUR="+strings.Join(hours, ",")+";BYMINUTE="+strconv.Itoa(minute)+until)
		}
	}
	return strings.Join(lines, "\n")
}
