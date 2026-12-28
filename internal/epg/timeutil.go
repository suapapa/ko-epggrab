package epg

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

// KST is the Korea Standard Time (Asia/Seoul, UTC+9) location.
var KST *time.Location

func init() {
	loc, err := time.LoadLocation("Asia/Seoul")
	if err != nil {
		loc = time.FixedZone("KST", 9*60*60)
	}
	KST = loc
}

// NowKST returns the current time in KST.
func NowKST() time.Time {
	return time.Now().In(KST)
}

// TodayKST returns today's date at 00:00:00 KST.
func TodayKST() time.Time {
	now := NowKST()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, KST)
}

// DateKST creates a midnight KST time for the given year, month, day.
func DateKST(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, KST)
}

// ParseYYYYMMDD parses a "YYYYMMDD" string as midnight KST.
func ParseYYYYMMDD(s string) (time.Time, error) {
	t, err := time.ParseInLocation("20060102", strings.TrimSpace(s), KST)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse date %q: %w", s, err)
	}
	return t, nil
}

// ParseYYYYMMDDDash parses a "YYYY-MM-DD" string as midnight KST.
func ParseYYYYMMDDDash(s string) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(s), KST)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse date %q: %w", s, err)
	}
	return t, nil
}

// ParseTimeToDuration parses HHMM, HH:MM, HHMMSS, HH:MM:SS, or HHMMSS00 into a Duration.
// Supports hours >= 24 (e.g., "24:30", "25:15:00") commonly used in Korean broadcast schedules.
func ParseTimeToDuration(value string) (time.Duration, bool) {
	text := strings.TrimSpace(value)
	if text == "" {
		return 0, false
	}
	normalized := strings.ReplaceAll(text, ":", "")
	for _, r := range normalized {
		if r < '0' || r > '9' {
			return 0, false
		}
	}

	var hour, minute, second int
	var err error
	switch len(normalized) {
	case 4:
		hour, err = strconv.Atoi(normalized[:2])
		if err != nil {
			return 0, false
		}
		minute, err = strconv.Atoi(normalized[2:4])
		if err != nil {
			return 0, false
		}
	case 6, 8:
		hour, err = strconv.Atoi(normalized[:2])
		if err != nil {
			return 0, false
		}
		minute, err = strconv.Atoi(normalized[2:4])
		if err != nil {
			return 0, false
		}
		second, err = strconv.Atoi(normalized[4:6])
		if err != nil {
			return 0, false
		}
	default:
		return 0, false
	}

	if minute > 59 || second > 59 {
		return 0, false
	}
	return time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute + time.Duration(second)*time.Second, true
}

// NormText trims surrounding whitespace from s.
func NormText(s string) string {
	return strings.TrimSpace(s)
}
