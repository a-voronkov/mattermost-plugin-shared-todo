package main

import (
	"fmt"
	"strconv"
	"strings"
)

// Summary uses the schedule's zone, rather than the viewer's, so the displayed wall clocks
// keep their meaning when the viewer changes time zones or crosses a DST boundary.
func (s Schedule) Summary(locale string) string {
	r, err := NewRecurrence(s)
	if err != nil {
		return ""
	}
	s = r.schedule
	ru := strings.HasPrefix(locale, "ru")
	text := ""
	switch s.Freq {
	case FreqDaily:
		text = schedulePeriod(s.Interval, "day", ru)
	case FreqWeekly:
		if s.Interval == 1 && strings.Join(s.Weekdays, ",") == "MO,TU,WE,TH,FR" {
			text = "Every weekday"
			if ru {
				text = "По будням"
			}
		} else {
			names := [...]string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
			if ru {
				names = [...]string{"пн", "вт", "ср", "чт", "пт", "сб", "вс"}
			}
			days := make([]string, 0, len(s.Weekdays))
			for _, weekday := range s.Weekdays {
				days = append(days, names[scheduleWeekdayIndex(weekday)])
			}
			separator := " on "
			if ru {
				separator = ": "
			}
			text = schedulePeriod(s.Interval, "week", ru) + separator + strings.Join(days, ", ")
		}
	case FreqMonthly:
		text = schedulePeriod(s.Interval, "month", ru)
		if s.MonthNth != nil {
			text += scheduleNthText(*s.MonthNth, ru)
		} else {
			days := make([]string, 0, len(s.MonthDays))
			for _, day := range s.MonthDays {
				part := "day " + strconv.Itoa(day)
				if ru {
					part = strconv.Itoa(day) + "-го"
				}
				if day == -1 {
					part = "the last day"
					if ru {
						part = "в последний день"
					}
				}
				days = append(days, part)
			}
			separator := " on "
			if ru {
				separator = ": "
			}
			text += separator + scheduleJoin(days, ru)
		}
	}
	at, until := " at ", ", until "
	if ru {
		at, until = " в ", ", до "
	}
	text += at + scheduleJoin(s.Times, ru) + " (" + s.Timezone + ")"
	if s.Until != "" {
		text += until + s.Until
	}
	return text
}

func scheduleJoin(parts []string, ru bool) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	conjunction := " and "
	if ru {
		conjunction = " и "
	}
	return strings.Join(parts[:len(parts)-1], ", ") + conjunction + parts[len(parts)-1]
}

func schedulePeriod(n int, unit string, ru bool) string {
	if !ru {
		if n == 1 {
			return "Every " + unit
		}
		return fmt.Sprintf("Every %d %ss", n, unit)
	}
	forms := map[string][3]string{
		"day":   {"день", "дня", "дней"},
		"week":  {"неделю", "недели", "недель"},
		"month": {"месяц", "месяца", "месяцев"},
	}
	form := 2
	if n%100 < 11 || n%100 > 14 {
		if n%10 == 1 {
			form = 0
		} else if n%10 >= 2 && n%10 <= 4 {
			form = 1
		}
	}
	prefix := "Каждые"
	if form == 0 {
		prefix = "Каждый"
		if unit == "week" {
			prefix = "Каждую"
		}
	}
	if n == 1 {
		return prefix + " " + forms[unit][form]
	}
	return fmt.Sprintf("%s %d %s", prefix, n, forms[unit][form])
}

func scheduleNthText(nth MonthNth, ru bool) string {
	i := scheduleWeekdayIndex(nth.Weekday)
	ordinal := nth.Ordinal
	if ordinal == -1 {
		ordinal = 5
	}
	if !ru {
		ordinals := [...]string{"", "first", "second", "third", "fourth", "last"}
		weekdays := [...]string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}
		return " on the " + ordinals[ordinal] + " " + weekdays[i]
	}
	// Russian ordinals agree with the weekday's gender and take the accusative after в.
	masculine := [...]string{"", "первый", "второй", "третий", "четвёртый", "последний"}
	feminine := [...]string{"", "первую", "вторую", "третью", "четвёртую", "последнюю"}
	neuter := [...]string{"", "первое", "второе", "третье", "четвёртое", "последнее"}
	weekdays := [...]string{"понедельник", "вторник", "среду", "четверг", "пятницу", "субботу", "воскресенье"}
	word := masculine[ordinal]
	if i == 2 || i == 4 || i == 5 {
		word = feminine[ordinal]
	}
	if i == 6 {
		word = neuter[ordinal]
	}
	preposition := " в "
	if ordinal == 2 {
		preposition = " во "
	}
	return preposition + word + " " + weekdays[i]
}
