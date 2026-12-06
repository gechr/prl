package constant

import (
	"time"
)

// DaysPerWeek is the number of days in a week.
const DaysPerWeek = 7

// Duration multipliers in seconds.
const (
	SecsPerMinute = int64(time.Minute / time.Second)
	SecsPerHour   = int64(time.Hour / time.Second)
	SecsPerDay    = int64(24 * time.Hour / time.Second)
	SecsPerWeek   = int64(DaysPerWeek) * SecsPerDay
	SecsPerMonth  = int64(30) * SecsPerDay
	SecsPerYear   = int64(365) * SecsPerDay
)

// Time-unit tokens parsed in relative-date expressions.
const (
	UnitYear    = "year"
	UnitYears   = "years"
	UnitMonth   = "month"
	UnitMonths  = "months"
	UnitWeek    = "week"
	UnitWeeks   = "weeks"
	UnitDay     = "day"
	UnitDays    = "days"
	UnitHour    = "hour"
	UnitHours   = "hours"
	UnitMinute  = "minute"
	UnitMinutes = "minutes"
	UnitSecond  = "second"
	UnitSeconds = "seconds"
)
