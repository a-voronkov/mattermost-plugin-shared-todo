package main

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func scheduleInstant(t *testing.T, value string) time.Time {
	t.Helper()
	instant, err := time.Parse(time.RFC3339, value)
	require.NoError(t, err)
	return instant
}

func TestNormalizeSchedule(t *testing.T) {
	today := scheduleInstant(t, "2026-12-03T23:30:00Z")
	base := Schedule{Freq: FreqDaily, Interval: 1, Times: []string{"09:00"}, Timezone: "UTC", Start: "2026-12-01"}
	tests := []struct {
		name      string
		change    func(*Schedule)
		defaultTZ string
		field     string
		want      func(*Schedule)
	}{
		{name: "missing frequency", change: func(s *Schedule) { s.Freq = "" }, field: "freq"},
		{name: "unknown frequency", change: func(s *Schedule) { s.Freq = "yearly" }, field: "freq"},
		{name: "default interval", change: func(s *Schedule) { s.Interval = 0 }},
		{name: "negative interval", change: func(s *Schedule) { s.Interval = -1 }, field: "interval"},
		{name: "large interval", change: func(s *Schedule) { s.Interval = 100 }, field: "interval"},
		{name: "maximum interval", change: func(s *Schedule) { s.Interval = 99 }, want: func(s *Schedule) { s.Interval = 99 }},
		{name: "weekly needs weekdays", change: func(s *Schedule) { s.Freq = FreqWeekly }, field: "weekdays"},
		{name: "lowercase weekday", change: func(s *Schedule) { s.Freq = FreqWeekly; s.Weekdays = []string{"fr", "MO", "MO"} }, field: "weekdays"},
		{name: "unknown weekday", change: func(s *Schedule) { s.Freq = FreqWeekly; s.Weekdays = []string{"XX"} }, field: "weekdays"},
		{name: "sorted weekdays", change: func(s *Schedule) { s.Freq = FreqWeekly; s.Weekdays = []string{"FR", "MO", "MO"} }, want: func(s *Schedule) { s.Freq = FreqWeekly; s.Weekdays = []string{"MO", "FR"} }},
		{name: "daily forbids weekdays", change: func(s *Schedule) { s.Weekdays = []string{"MO"} }, field: "weekdays"},
		{name: "monthly forbids weekdays", change: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthDays = []int{1}; s.Weekdays = []string{"MO"} }, field: "weekdays"},
		{name: "monthly needs one mode", change: func(s *Schedule) { s.Freq = FreqMonthly }, field: "month_days"},
		{name: "monthly forbids both modes", change: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthDays = []int{1}; s.MonthNth = &MonthNth{1, "MO"} }, field: "month_nth"},
		{name: "daily forbids month days", change: func(s *Schedule) { s.MonthDays = []int{1} }, field: "month_days"},
		{name: "weekly forbids month nth", change: func(s *Schedule) { s.Freq = FreqWeekly; s.Weekdays = []string{"MO"}; s.MonthNth = &MonthNth{1, "MO"} }, field: "month_nth"},
		{name: "month day zero", change: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthDays = []int{0} }, field: "month_days"},
		{name: "month day 32", change: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthDays = []int{32} }, field: "month_days"},
		{name: "month day negative", change: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthDays = []int{-2} }, field: "month_days"},
		{name: "sorted month days", change: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthDays = []int{31, -1, 1, 1} }, want: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthDays = []int{1, 31, -1} }},
		{name: "ordinal zero", change: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthNth = &MonthNth{0, "MO"} }, field: "month_nth.ordinal"},
		{name: "ordinal five", change: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthNth = &MonthNth{5, "MO"} }, field: "month_nth.ordinal"},
		{name: "ordinal negative", change: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthNth = &MonthNth{-2, "MO"} }, field: "month_nth.ordinal"},
		{name: "nth weekday invalid", change: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthNth = &MonthNth{1, "mo"} }, field: "month_nth.weekday"},
		{name: "valid nth", change: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthNth = &MonthNth{4, "SU"} }, want: func(s *Schedule) { s.Freq = FreqMonthly; s.MonthNth = &MonthNth{4, "SU"} }},
		{name: "no times", change: func(s *Schedule) { s.Times = nil }, field: "times"},
		{name: "too many times before deduplication", change: func(s *Schedule) {
			s.Times = make([]string, 25)
			for i := range s.Times {
				s.Times[i] = "09:00"
			}
		}, field: "times"},
		{name: "hour 24", change: func(s *Schedule) { s.Times = []string{"24:00"} }, field: "times"},
		{name: "short hour", change: func(s *Schedule) { s.Times = []string{"9:00"} }, field: "times"},
		{name: "minute 60", change: func(s *Schedule) { s.Times = []string{"09:60"} }, field: "times"},
		{name: "time suffix", change: func(s *Schedule) { s.Times = []string{"09:00Z"} }, field: "times"},
		{name: "non digits", change: func(s *Schedule) { s.Times = []string{"ab:cd"} }, field: "times"},
		{name: "sorted times", change: func(s *Schedule) { s.Times = []string{"13:00", "09:00", "09:00"} }, want: func(s *Schedule) { s.Times = []string{"09:00", "13:00"} }},
		{name: "time limits", change: func(s *Schedule) { s.Times = []string{"23:59", "00:00"} }, want: func(s *Schedule) { s.Times = []string{"00:00", "23:59"} }},
		{name: "unknown timezone", change: func(s *Schedule) { s.Timezone = "Mars/Base" }, field: "timezone"},
		{name: "default timezone", change: func(s *Schedule) { s.Timezone = "" }, defaultTZ: "Europe/Berlin", want: func(s *Schedule) { s.Timezone = "Europe/Berlin" }},
		{name: "fallback UTC", change: func(s *Schedule) { s.Timezone = "" }},
		// The default is the user's profile, which the caller did not choose: never a reason to refuse.
		{name: "invalid default timezone", change: func(s *Schedule) { s.Timezone = "" }, defaultTZ: "Mars/Base"},
		{name: "server-local timezone", change: func(s *Schedule) { s.Timezone = "Local" }, field: "timezone"},
		{name: "explicit timezone wins", defaultTZ: "Mars/Base"},
		{name: "today in zone", change: func(s *Schedule) { s.Start = ""; s.Timezone = "Asia/Tokyo" }, want: func(s *Schedule) { s.Start = "2026-12-04"; s.Timezone = "Asia/Tokyo" }},
		{name: "invalid start", change: func(s *Schedule) { s.Start = "2026-02-30" }, field: "start"},
		{name: "short date", change: func(s *Schedule) { s.Start = "2026-2-03" }, field: "start"},
		{name: "invalid until", change: func(s *Schedule) { s.Until = "2027-02-29" }, field: "until"},
		{name: "until before start", change: func(s *Schedule) { s.Until = "2026-11-30" }, field: "until"},
		{name: "until equals start", change: func(s *Schedule) { s.Until = s.Start }, want: func(s *Schedule) { s.Until = s.Start }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := base
			if tt.change != nil {
				tt.change(&s)
			}
			got, err := NormalizeSchedule(s, tt.defaultTZ, today)
			if tt.field != "" {
				require.Error(t, err)
				ae, ok := asAPIError(err)
				require.True(t, ok)
				assert.Equal(t, http.StatusBadRequest, ae.Status)
				assert.Contains(t, err.Error(), "schedule."+tt.field)
				return
			}
			require.NoError(t, err)
			want := base
			if tt.want != nil {
				tt.want(&want)
			}
			assert.Equal(t, want, got)
			again, err := NormalizeSchedule(got, tt.defaultTZ, today)
			require.NoError(t, err)
			assert.Equal(t, got, again, "normalization must be idempotent")
		})
	}
}

func TestNormalizeScheduleOwnsItsLists(t *testing.T) {
	for _, s := range []Schedule{
		{Freq: FreqWeekly, Weekdays: []string{"FR", "MO", "MO"}},
		{Freq: FreqMonthly, MonthDays: []int{31, -1, 1, 1}},
		{Freq: FreqMonthly, MonthNth: &MonthNth{1, "MO"}},
	} {
		t.Run(s.Freq+fmt.Sprint(s.MonthNth), func(t *testing.T) {
			s.Times, s.Timezone, s.Start = []string{"13:00", "09:00", "09:00"}, "UTC", "2026-12-01"
			got, err := NormalizeSchedule(s, "", time.Time{})
			require.NoError(t, err)
			assert.Equal(t, []string{"13:00", "09:00", "09:00"}, s.Times)
			got.Times[0] = "00:00"
			assert.Equal(t, "13:00", s.Times[0])
			if len(got.Weekdays) > 0 {
				got.Weekdays[0] = "SU"
				assert.Equal(t, "FR", s.Weekdays[0])
			}
			if len(got.MonthDays) > 0 {
				got.MonthDays[0] = 2
				assert.Equal(t, 31, s.MonthDays[0])
			}
			if got.MonthNth != nil {
				got.MonthNth.Ordinal = 2
				assert.Equal(t, 1, s.MonthNth.Ordinal)
			}
		})
	}
}

func TestRecurrence(t *testing.T) {
	tests := []struct {
		name     string
		schedule Schedule
		from     string
		want     []string
	}{
		{"daily interval", Schedule{Freq: FreqDaily, Interval: 2, Start: "2026-12-01"}, "2026-12-01T09:00:00Z", []string{"2026-12-01T09:00:00Z", "2026-12-03T09:00:00Z", "2026-12-05T09:00:00Z"}},
		{"weekly Monday anchor", Schedule{Freq: FreqWeekly, Interval: 2, Weekdays: []string{"MO", "FR"}, Start: "2026-12-02"}, "2026-12-01T00:00:00Z", []string{"2026-12-04T09:00:00Z", "2026-12-14T09:00:00Z", "2026-12-18T09:00:00Z"}},
		{"month day 31", Schedule{Freq: FreqMonthly, MonthDays: []int{31}, Start: "2027-01-01"}, "2027-01-01T00:00:00Z", []string{"2027-01-31T09:00:00Z", "2027-03-31T09:00:00Z", "2027-05-31T09:00:00Z"}},
		{"last month day", Schedule{Freq: FreqMonthly, MonthDays: []int{-1}, Start: "2027-01-01"}, "2027-01-01T00:00:00Z", []string{"2027-01-31T09:00:00Z", "2027-02-28T09:00:00Z", "2027-03-31T09:00:00Z"}},
		{"leap February", Schedule{Freq: FreqMonthly, MonthDays: []int{30, -1}, Start: "2028-02-01"}, "2028-02-01T00:00:00Z", []string{"2028-02-29T09:00:00Z", "2028-03-30T09:00:00Z", "2028-03-31T09:00:00Z"}},
		{"coincident last day", Schedule{Freq: FreqMonthly, MonthDays: []int{30, -1}, Start: "2027-04-01"}, "2027-04-01T00:00:00Z", []string{"2027-04-30T09:00:00Z", "2027-05-30T09:00:00Z", "2027-05-31T09:00:00Z"}},
		{"quarterly", Schedule{Freq: FreqMonthly, Interval: 3, MonthDays: []int{1}, Start: "2027-01-02"}, "2027-01-01T00:00:00Z", []string{"2027-04-01T09:00:00Z", "2027-07-01T09:00:00Z", "2027-10-01T09:00:00Z"}},
		{"last Friday", Schedule{Freq: FreqMonthly, MonthNth: &MonthNth{-1, "FR"}, Start: "2027-01-01"}, "2027-01-01T00:00:00Z", []string{"2027-01-29T09:00:00Z", "2027-02-26T09:00:00Z", "2027-03-26T09:00:00Z"}},
		{"first Monday", Schedule{Freq: FreqMonthly, MonthNth: &MonthNth{1, "MO"}, Start: "2027-01-01"}, "2027-01-01T00:00:00Z", []string{"2027-01-04T09:00:00Z", "2027-02-01T09:00:00Z", "2027-03-01T09:00:00Z"}},
		{"multiple times", Schedule{Freq: FreqDaily, Start: "2026-12-01", Times: []string{"09:00", "13:00", "18:30"}}, "2026-12-01T09:00:00Z", []string{"2026-12-01T09:00:00Z", "2026-12-01T13:00:00Z", "2026-12-01T18:30:00Z", "2026-12-02T09:00:00Z"}},
		{"until inclusive", Schedule{Freq: FreqDaily, Start: "2026-12-01", Until: "2026-12-02", Times: []string{"00:00", "23:59"}}, "2026-12-01T23:59:00Z", []string{"2026-12-01T23:59:00Z", "2026-12-02T00:00:00Z", "2026-12-02T23:59:00Z"}},
		{"Moscow civil days", Schedule{Freq: FreqDaily, Interval: 2, Start: "2026-12-01", Timezone: "Europe/Moscow"}, "2026-11-30T23:00:00Z", []string{"2026-12-01T06:00:00Z", "2026-12-03T06:00:00Z"}},
		{"New York gap", Schedule{Freq: FreqDaily, Start: "2027-03-14", Times: []string{"02:30"}, Timezone: "America/New_York"}, "2027-03-14T00:00:00Z", []string{"2027-03-14T07:30:00Z", "2027-03-15T06:30:00Z"}},
		{"New York overlap", Schedule{Freq: FreqDaily, Start: "2027-11-07", Times: []string{"01:30"}, Timezone: "America/New_York"}, "2027-11-07T00:00:00Z", []string{"2027-11-07T05:30:00Z", "2027-11-08T06:30:00Z"}},
		{"Berlin gap", Schedule{Freq: FreqDaily, Start: "2027-03-28", Times: []string{"02:30"}, Timezone: "Europe/Berlin"}, "2027-03-28T00:00:00Z", []string{"2027-03-28T01:30:00Z", "2027-03-29T00:30:00Z"}},
		{"Berlin overlap", Schedule{Freq: FreqDaily, Start: "2027-10-31", Times: []string{"02:30"}, Timezone: "Europe/Berlin"}, "2027-10-31T00:00:00Z", []string{"2027-10-31T00:30:00Z", "2027-11-01T01:30:00Z"}},
		{"gap reorders times", Schedule{Freq: FreqDaily, Start: "2027-03-14", Until: "2027-03-14", Times: []string{"02:30", "03:00", "03:30"}, Timezone: "America/New_York"}, "2027-03-14T00:00:00Z", []string{"2027-03-14T07:00:00Z", "2027-03-14T07:30:00Z"}},
		{"half hour gap", Schedule{Freq: FreqDaily, Start: "2027-10-03", Times: []string{"02:15"}, Timezone: "Australia/Lord_Howe"}, "2027-10-02T00:00:00Z", []string{"2027-10-02T15:45:00Z", "2027-10-03T15:15:00Z"}},
		{"skipped civil date", Schedule{Freq: FreqDaily, Start: "2011-12-30", Until: "2011-12-30", Times: []string{"09:00"}, Timezone: "Pacific/Apia"}, "2011-12-30T19:00:00Z", []string{"2011-12-30T19:00:00Z"}},
		{"century leap gap", Schedule{Freq: FreqMonthly, Interval: 12, Start: "2096-02-29", MonthDays: []int{29}}, "2096-02-29T09:00:00Z", []string{"2096-02-29T09:00:00Z", "2104-02-29T09:00:00Z"}},
		{"zero time is an occurrence", Schedule{Freq: FreqDaily, Start: "0001-01-01", Until: "0001-01-01", Times: []string{"00:00"}}, "0001-01-01T00:00:00Z", []string{"0001-01-01T00:00:00Z"}},
		{"until uses local date", Schedule{Freq: FreqDaily, Start: "2027-03-13", Until: "2027-03-14", Times: []string{"23:59"}, Timezone: "America/New_York"}, "2027-03-14T00:00:00Z", []string{"2027-03-14T04:59:00Z", "2027-03-15T03:59:00Z"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.schedule
			if len(s.Times) == 0 {
				s.Times = []string{"09:00"}
			}
			s, err := NormalizeSchedule(s, "", time.Time{})
			require.NoError(t, err)
			r, err := NewRecurrence(s)
			require.NoError(t, err)
			from := scheduleInstant(t, tt.from)
			got := r.Upcoming(from, len(tt.want))
			require.Len(t, got, len(tt.want))
			for i, value := range tt.want {
				want := scheduleInstant(t, value)
				assert.True(t, got[i].Equal(want), "occurrence %d: got %s, want %s", i, got[i], want)
				latest, ok := r.LatestAtOrBefore(want)
				require.True(t, ok)
				assert.True(t, latest.Equal(want))
				latest, ok = r.LatestAtOrBefore(want.Add(29 * time.Second))
				require.True(t, ok)
				assert.True(t, latest.Equal(want))
				if i > 0 {
					next, found := r.NextAfter(got[i-1])
					require.True(t, found)
					assert.True(t, next.Equal(want))
				}
			}
			before := scheduleInstant(t, s.Start+"T00:00:00Z").Add(-72 * time.Hour)
			_, ok := r.LatestAtOrBefore(before)
			assert.False(t, ok)
			assert.Empty(t, r.Upcoming(from, 0))
			assert.Empty(t, r.Upcoming(from, -1))
			if s.Until != "" {
				_, ok = r.NextAfter(got[len(got)-1])
				assert.False(t, ok)
			}
		})
	}
}

func TestRecurrenceQueries(t *testing.T) {
	tests := []struct{ name, query, next, latest string }{
		{"before start", "2026-11-30T23:59:00Z", "2026-12-01T09:00:00Z", ""},
		{"strict next", "2026-12-01T09:00:00Z", "2026-12-03T09:00:00Z", "2026-12-01T09:00:00Z"},
		{"between days", "2026-12-04T10:00:00Z", "2026-12-05T09:00:00Z", "2026-12-03T09:00:00Z"},
		{"last occurrence", "2026-12-05T09:00:00Z", "", "2026-12-05T09:00:00Z"},
		{"after until", "2036-12-05T09:00:00Z", "", "2026-12-05T09:00:00Z"},
	}
	s := Schedule{Freq: FreqDaily, Interval: 2, Start: "2026-12-01", Until: "2026-12-05", Timezone: "UTC", Times: []string{"09:00"}}
	r, err := NewRecurrence(s)
	require.NoError(t, err)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query := scheduleInstant(t, tt.query)
			for _, check := range []struct {
				want string
				find func(time.Time) (time.Time, bool)
			}{{tt.next, r.NextAfter}, {tt.latest, r.LatestAtOrBefore}} {
				got, ok := check.find(query)
				if check.want == "" {
					assert.False(t, ok)
					assert.True(t, got.IsZero())
					continue
				}
				require.True(t, ok)
				assert.True(t, got.Equal(scheduleInstant(t, check.want)), "got %s, want %s", got, check.want)
			}
		})
	}
}

func TestRecurrenceOverlapNeverRepeats(t *testing.T) {
	for _, tt := range []struct{ zone, start, clock, between, latest, next string }{
		{"America/New_York", "2027-11-07", "01:30", "2027-11-07T06:15:00Z", "2027-11-07T05:30:00Z", "2027-11-08T06:30:00Z"},
		{"Europe/Berlin", "2027-10-31", "02:30", "2027-10-31T01:15:00Z", "2027-10-31T00:30:00Z", "2027-11-01T01:30:00Z"},
	} {
		t.Run(tt.zone, func(t *testing.T) {
			r, err := NewRecurrence(Schedule{Freq: FreqDaily, Interval: 1, Start: tt.start, Times: []string{tt.clock}, Timezone: tt.zone})
			require.NoError(t, err)
			query := scheduleInstant(t, tt.between)
			latest, ok := r.LatestAtOrBefore(query)
			require.True(t, ok)
			assert.True(t, latest.Equal(scheduleInstant(t, tt.latest)))
			next, ok := r.NextAfter(query)
			require.True(t, ok)
			assert.True(t, next.Equal(scheduleInstant(t, tt.next)))
		})
	}
}

func TestRecurrenceOldScheduleIsFast(t *testing.T) {
	clocks := make([]string, 24)
	for hour := range clocks {
		clocks[hour] = fmt.Sprintf("%02d:00", hour)
	}
	r, err := NewRecurrence(Schedule{Freq: FreqDaily, Interval: 1, Start: "2023-12-03", Times: clocks, Timezone: "UTC"})
	require.NoError(t, err)
	query := scheduleInstant(t, "2026-12-03T18:30:00Z")
	started := time.Now()
	latest, ok := r.LatestAtOrBefore(query)
	elapsed := time.Since(started)
	require.True(t, ok)
	assert.True(t, latest.Equal(scheduleInstant(t, "2026-12-03T18:00:00Z")))
	assert.Less(t, elapsed, 50*time.Millisecond)
	next, ok := r.NextAfter(query)
	require.True(t, ok)
	assert.True(t, next.Equal(scheduleInstant(t, "2026-12-03T19:00:00Z")))
	assert.Len(t, r.Upcoming(query, 10), 10)
}

func TestRecurrenceImpossibleMonthIsBounded(t *testing.T) {
	r, err := NewRecurrence(Schedule{Freq: FreqMonthly, Interval: 48, MonthDays: []int{29}, Start: "2027-02-01", Times: []string{"09:00"}, Timezone: "UTC"})
	require.NoError(t, err)
	query := scheduleInstant(t, "2039-02-01T00:00:00Z")
	_, ok := r.NextAfter(query)
	assert.False(t, ok)
	_, ok = r.LatestAtOrBefore(query)
	assert.False(t, ok)
	assert.Empty(t, r.Upcoming(query, 3))
}

func TestNewRecurrenceRejectsCorruptData(t *testing.T) {
	for _, change := range []func(*Schedule){
		func(s *Schedule) { s.Freq = "broken" }, func(s *Schedule) { s.Interval = -1 },
		func(s *Schedule) { s.Start = "broken" }, func(s *Schedule) { s.Until = "2026-01-01" },
		func(s *Schedule) { s.Timezone = "Mars/Base" }, func(s *Schedule) { s.Times = []string{"24:00"} },
		func(s *Schedule) { s.Freq = FreqMonthly }, func(s *Schedule) { s.Freq = FreqWeekly },
		func(s *Schedule) { s.Interval = 0 }, func(s *Schedule) { s.Start = "" }, func(s *Schedule) { s.Timezone = "" },
	} {
		s := Schedule{Freq: FreqDaily, Interval: 1, Start: "2026-12-01", Timezone: "UTC", Times: []string{"09:00"}}
		change(&s)
		r, err := NewRecurrence(s)
		assert.Error(t, err)
		assert.Nil(t, r)
	}
}

func TestScheduleRRule(t *testing.T) {
	tests := []struct {
		name     string
		schedule Schedule
		want     string
	}{
		{"weekdays", Schedule{Freq: FreqWeekly, Weekdays: []string{"MO", "TU", "WE", "TH", "FR"}, Times: []string{"09:00", "13:00"}, Timezone: "Europe/Moscow"}, "DTSTART;TZID=Europe/Moscow:20261203T090000\nRRULE:FREQ=WEEKLY;INTERVAL=1;BYDAY=MO,TU,WE,TH,FR;BYHOUR=9,13;BYMINUTE=0"},
		{"two weeks", Schedule{Freq: FreqWeekly, Interval: 2, Weekdays: []string{"MO", "FR"}}, "DTSTART;TZID=UTC:20261203T090000\nRRULE:FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,FR;BYHOUR=9;BYMINUTE=0"},
		{"different minutes", Schedule{Freq: FreqDaily, Interval: 3, Times: []string{"09:30", "13:00", "18:30"}}, "DTSTART;TZID=UTC:20261203T093000\nRRULE:FREQ=DAILY;INTERVAL=3;BYHOUR=13;BYMINUTE=0\nRRULE:FREQ=DAILY;INTERVAL=3;BYHOUR=9,18;BYMINUTE=30"},
		{"month days and UTC until", Schedule{Freq: FreqMonthly, MonthDays: []int{1, -1}, Until: "2027-01-31"}, "DTSTART;TZID=UTC:20261203T090000\nRRULE:FREQ=MONTHLY;INTERVAL=1;BYMONTHDAY=1,-1;BYHOUR=9;BYMINUTE=0;UNTIL=20270131T235959Z"},
		{"last Friday and zoned until", Schedule{Freq: FreqMonthly, MonthNth: &MonthNth{-1, "FR"}, Timezone: "Europe/Moscow", Until: "2027-01-31"}, "DTSTART;TZID=Europe/Moscow:20261203T090000\nRRULE:FREQ=MONTHLY;INTERVAL=1;BYDAY=-1FR;BYHOUR=9;BYMINUTE=0;UNTIL=20270131T205959Z"},
		{"first Monday", Schedule{Freq: FreqMonthly, Interval: 3, MonthNth: &MonthNth{1, "MO"}}, "DTSTART;TZID=UTC:20261203T090000\nRRULE:FREQ=MONTHLY;INTERVAL=3;BYDAY=1MO;BYHOUR=9;BYMINUTE=0"},
		{"until across UTC date", Schedule{Freq: FreqDaily, Timezone: "America/New_York", Until: "2027-03-14"}, "DTSTART;TZID=America/New_York:20261203T090000\nRRULE:FREQ=DAILY;INTERVAL=1;BYHOUR=9;BYMINUTE=0;UNTIL=20270315T035959Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.schedule
			s.Start = "2026-12-03"
			if len(s.Times) == 0 {
				s.Times = []string{"09:00"}
			}
			s, err := NormalizeSchedule(s, "", time.Time{})
			require.NoError(t, err)
			assert.Equal(t, tt.want, s.RRule())
		})
	}
}

func TestScheduleSummary(t *testing.T) {
	tests := []struct {
		name     string
		schedule Schedule
		en, ru   string
	}{
		{"daily", Schedule{Freq: FreqDaily}, "Every day at 09:00 (UTC)", "Каждый день в 09:00 (UTC)"},
		{"three days", Schedule{Freq: FreqDaily, Interval: 3}, "Every 3 days at 09:00 (UTC)", "Каждые 3 дня в 09:00 (UTC)"},
		{"five days", Schedule{Freq: FreqDaily, Interval: 5}, "Every 5 days at 09:00 (UTC)", "Каждые 5 дней в 09:00 (UTC)"},
		{"eleven days", Schedule{Freq: FreqDaily, Interval: 11}, "Every 11 days at 09:00 (UTC)", "Каждые 11 дней в 09:00 (UTC)"},
		{"fourteen days", Schedule{Freq: FreqDaily, Interval: 14}, "Every 14 days at 09:00 (UTC)", "Каждые 14 дней в 09:00 (UTC)"},
		{"twenty one days", Schedule{Freq: FreqDaily, Interval: 21}, "Every 21 days at 09:00 (UTC)", "Каждый 21 день в 09:00 (UTC)"},
		{"twenty two days", Schedule{Freq: FreqDaily, Interval: 22}, "Every 22 days at 09:00 (UTC)", "Каждые 22 дня в 09:00 (UTC)"},
		{"weekdays", Schedule{Freq: FreqWeekly, Weekdays: []string{"MO", "TU", "WE", "TH", "FR"}, Times: []string{"09:00", "13:00"}, Timezone: "Europe/Moscow"}, "Every weekday at 09:00 and 13:00 (Europe/Moscow)", "По будням в 09:00 и 13:00 (Europe/Moscow)"},
		{"weekly", Schedule{Freq: FreqWeekly, Weekdays: []string{"MO", "WE"}}, "Every week on Mon, Wed at 09:00 (UTC)", "Каждую неделю: пн, ср в 09:00 (UTC)"},
		{"two weeks", Schedule{Freq: FreqWeekly, Interval: 2, Weekdays: []string{"FR"}}, "Every 2 weeks on Fri at 09:00 (UTC)", "Каждые 2 недели: пт в 09:00 (UTC)"},
		{"five weeks", Schedule{Freq: FreqWeekly, Interval: 5, Weekdays: []string{"SU"}}, "Every 5 weeks on Sun at 09:00 (UTC)", "Каждые 5 недель: вс в 09:00 (UTC)"},
		{"twelve weeks", Schedule{Freq: FreqWeekly, Interval: 12, Weekdays: []string{"TU"}}, "Every 12 weeks on Tue at 09:00 (UTC)", "Каждые 12 недель: вт в 09:00 (UTC)"},
		{"twenty one weeks", Schedule{Freq: FreqWeekly, Interval: 21, Weekdays: []string{"MO"}}, "Every 21 weeks on Mon at 09:00 (UTC)", "Каждую 21 неделю: пн в 09:00 (UTC)"},
		{"month dates", Schedule{Freq: FreqMonthly, MonthDays: []int{1, -1}}, "Every month on day 1 and the last day at 09:00 (UTC)", "Каждый месяц: 1-го и в последний день в 09:00 (UTC)"},
		{"two months", Schedule{Freq: FreqMonthly, Interval: 2, MonthDays: []int{1, 15, -1}, Times: []string{"09:00", "13:00", "18:30"}}, "Every 2 months on day 1, day 15 and the last day at 09:00, 13:00 and 18:30 (UTC)", "Каждые 2 месяца: 1-го, 15-го и в последний день в 09:00, 13:00 и 18:30 (UTC)"},
		{"five months", Schedule{Freq: FreqMonthly, Interval: 5, MonthDays: []int{-1}}, "Every 5 months on the last day at 09:00 (UTC)", "Каждые 5 месяцев: в последний день в 09:00 (UTC)"},
		{"twenty one months", Schedule{Freq: FreqMonthly, Interval: 21, MonthDays: []int{1}}, "Every 21 months on day 1 at 09:00 (UTC)", "Каждый 21 месяц: 1-го в 09:00 (UTC)"},
		{"last Friday", Schedule{Freq: FreqMonthly, MonthNth: &MonthNth{-1, "FR"}}, "Every month on the last Friday at 09:00 (UTC)", "Каждый месяц в последнюю пятницу в 09:00 (UTC)"},
		{"first Monday", Schedule{Freq: FreqMonthly, MonthNth: &MonthNth{1, "MO"}}, "Every month on the first Monday at 09:00 (UTC)", "Каждый месяц в первый понедельник в 09:00 (UTC)"},
		{"second Wednesday", Schedule{Freq: FreqMonthly, MonthNth: &MonthNth{2, "WE"}}, "Every month on the second Wednesday at 09:00 (UTC)", "Каждый месяц во вторую среду в 09:00 (UTC)"},
		{"third Sunday", Schedule{Freq: FreqMonthly, MonthNth: &MonthNth{3, "SU"}}, "Every month on the third Sunday at 09:00 (UTC)", "Каждый месяц в третье воскресенье в 09:00 (UTC)"},
		{"fourth Saturday", Schedule{Freq: FreqMonthly, MonthNth: &MonthNth{4, "SA"}}, "Every month on the fourth Saturday at 09:00 (UTC)", "Каждый месяц в четвёртую субботу в 09:00 (UTC)"},
		{"until", Schedule{Freq: FreqDaily, Until: "2027-01-31"}, "Every day at 09:00 (UTC), until 2027-01-31", "Каждый день в 09:00 (UTC), до 2027-01-31"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.schedule
			s.Start = "2026-12-03"
			if len(s.Times) == 0 {
				s.Times = []string{"09:00"}
			}
			s, err := NormalizeSchedule(s, "", time.Time{})
			require.NoError(t, err)
			for _, locale := range []string{"en", "en-US", "de", ""} {
				assert.Equal(t, tt.en, s.Summary(locale), locale)
			}
			for _, locale := range []string{"ru", "ru-RU", "ru_BY"} {
				assert.Equal(t, tt.ru, s.Summary(locale), locale)
			}
		})
	}
}
