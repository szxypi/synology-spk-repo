package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"syno-docker-updater/internal/config"
)

// Expr represents a parsed 5-field standard cron expression:
// minute (0-59), hour (0-23), dom (1-31), month (1-12), dow (0-6, 0=Sun, 7=Sun).
type Expr struct {
	Minutes [60]bool
	Hours   [24]bool
	DOM     [32]bool
	Months  [13]bool
	DOW     [7]bool
	DOMStar bool
	DOWStar bool
}

func Parse(expr string) (*Expr, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron 表达式需要 5 个字段（分 时 日 月 周），当前收到 %d 个", len(fields))
	}
	e := &Expr{
		DOMStar: fields[2] == "*",
		DOWStar: fields[4] == "*",
	}
	if err := parseField(fields[0], 0, 59, func(v int) { e.Minutes[v] = true }); err != nil {
		return nil, fmt.Errorf("分钟字段无效: %w", err)
	}
	if err := parseField(fields[1], 0, 23, func(v int) { e.Hours[v] = true }); err != nil {
		return nil, fmt.Errorf("小时字段无效: %w", err)
	}
	if err := parseField(fields[2], 1, 31, func(v int) { e.DOM[v] = true }); err != nil {
		return nil, fmt.Errorf("日期字段无效: %w", err)
	}
	if err := parseField(fields[3], 1, 12, func(v int) { e.Months[v] = true }); err != nil {
		return nil, fmt.Errorf("月份字段无效: %w", err)
	}
	if err := parseField(fields[4], 0, 7, func(v int) {
		if v == 7 {
			v = 0
		}
		e.DOW[v] = true
	}); err != nil {
		return nil, fmt.Errorf("星期字段无效: %w", err)
	}
	return e, nil
}

func parseField(field string, minVal, maxVal int, set func(int)) error {
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return fmt.Errorf("空分段")
		}
		step := 1
		rangePart := part
		if strings.Contains(part, "/") {
			sp := strings.Split(part, "/")
			if len(sp) != 2 {
				return fmt.Errorf("无效步长 %q", part)
			}
			n, err := strconv.Atoi(sp[1])
			if err != nil || n <= 0 {
				return fmt.Errorf("步长必须为正整数: %q", part)
			}
			step = n
			rangePart = sp[0]
		}
		var start, end int
		if rangePart == "*" {
			start, end = minVal, maxVal
		} else if strings.Contains(rangePart, "-") {
			rp := strings.Split(rangePart, "-")
			if len(rp) != 2 {
				return fmt.Errorf("无效区间 %q", rangePart)
			}
			a, err1 := strconv.Atoi(rp[0])
			b, err2 := strconv.Atoi(rp[1])
			if err1 != nil || err2 != nil || a < minVal || b > maxVal || a > b {
				return fmt.Errorf("区间越界 %q (允许 %d-%d)", rangePart, minVal, maxVal)
			}
			start, end = a, b
		} else {
			v, err := strconv.Atoi(rangePart)
			if err != nil || v < minVal || v > maxVal {
				return fmt.Errorf("数值越界 %q (允许 %d-%d)", rangePart, minVal, maxVal)
			}
			start = v
			if strings.Contains(part, "/") {
				end = maxVal
			} else {
				end = v
			}
		}
		for v := start; v <= end; v += step {
			set(v)
		}
	}
	return nil
}

func (e *Expr) Matches(t time.Time) bool {
	if !e.Minutes[t.Minute()] || !e.Hours[t.Hour()] || !e.Months[int(t.Month())] {
		return false
	}
	domMatch := e.DOM[t.Day()]
	dowMatch := e.DOW[int(t.Weekday())]
	if !e.DOMStar && !e.DOWStar {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

// Next returns the first time strictly after `from` (truncated to minute) matching the expression.
func (e *Expr) Next(from time.Time) (time.Time, bool) {
	t := from.Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(2, 0, 0)
	for t.Before(limit) {
		if !e.Months[int(t.Month())] {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		domMatch := e.DOM[t.Day()]
		dowMatch := e.DOW[int(t.Weekday())]
		dayOK := domMatch && dowMatch
		if !e.DOMStar && !e.DOWStar {
			dayOK = domMatch || dowMatch
		}
		if !dayOK {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !e.Hours[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if !e.Minutes[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t, true
	}
	return time.Time{}, false
}

func parseTimeOfDay(tod string) (int, int, error) {
	if tod == "" {
		return 4, 0, nil
	}
	parts := strings.Split(strings.TrimSpace(tod), ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("时间格式应为 HH:MM，当前为 %q", tod)
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, fmt.Errorf("时间越界 %q", tod)
	}
	return h, m, nil
}

// ToCronExpr converts a SchedulePolicy (daily/weekly/monthly/cron) to a 5-field cron expression.
// Returns empty string for interval_hours.
func ToCronExpr(p config.SchedulePolicy) (string, error) {
	switch p.Frequency {
	case "", "daily":
		h, m, err := parseTimeOfDay(p.TimeOfDay)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d %d * * *", m, h), nil
	case "weekly":
		h, m, err := parseTimeOfDay(p.TimeOfDay)
		if err != nil {
			return "", err
		}
		days := p.Weekdays
		if len(days) == 0 {
			days = []int{0}
		}
		var ds []string
		for _, d := range days {
			if d < 0 || d > 6 {
				return "", fmt.Errorf("星期必须在 0-6 之间")
			}
			ds = append(ds, strconv.Itoa(d))
		}
		return fmt.Sprintf("%d %d * * %s", m, h, strings.Join(ds, ",")), nil
	case "monthly":
		h, m, err := parseTimeOfDay(p.TimeOfDay)
		if err != nil {
			return "", err
		}
		days := p.MonthDays
		if len(days) == 0 {
			days = []int{1}
		}
		var ds []string
		for _, d := range days {
			if d < 1 || d > 31 {
				return "", fmt.Errorf("日期必须在 1-31 之间")
			}
			ds = append(ds, strconv.Itoa(d))
		}
		return fmt.Sprintf("%d %d %s * *", m, h, strings.Join(ds, ",")), nil
	case "cron":
		if _, err := Parse(p.CronExpr); err != nil {
			return "", err
		}
		return strings.TrimSpace(p.CronExpr), nil
	case "interval_hours":
		if p.IntervalHours <= 0 {
			return "", fmt.Errorf("间隔小时数必须大于 0")
		}
		return "", nil
	default:
		return "", fmt.Errorf("不支持的频次类型: %s", p.Frequency)
	}
}

// ValidatePolicy verifies a SchedulePolicy is syntactically valid.
func ValidatePolicy(p config.SchedulePolicy) error {
	if !p.Enabled {
		return nil
	}
	_, err := ToCronExpr(p)
	return err
}

// NextRun calculates the next scheduled run time for a policy given `now` and `lastRun`.
func NextRun(p config.SchedulePolicy, now time.Time, lastRun time.Time) (*time.Time, error) {
	if !p.Enabled {
		return nil, nil
	}
	if p.Frequency == "interval_hours" {
		hours := p.IntervalHours
		if hours <= 0 {
			hours = 24
		}
		interval := time.Duration(hours) * time.Hour
		var next time.Time
		if lastRun.IsZero() {
			next = now.Truncate(time.Minute).Add(time.Minute)
		} else {
			next = lastRun.Add(interval)
			if next.Before(now) {
				next = now.Truncate(time.Minute).Add(time.Minute)
			}
		}
		return &next, nil
	}
	exprStr, err := ToCronExpr(p)
	if err != nil {
		return nil, err
	}
	expr, err := Parse(exprStr)
	if err != nil {
		return nil, err
	}
	next, ok := expr.Next(now)
	if !ok {
		return nil, nil
	}
	return &next, nil
}

// IsDue returns true if the policy should trigger at `now` (evaluated once per minute).
func IsDue(p config.SchedulePolicy, now time.Time, lastRun time.Time) bool {
	if !p.Enabled {
		return false
	}
	nowMin := now.Truncate(time.Minute)
	if !lastRun.IsZero() && !lastRun.Truncate(time.Minute).Before(nowMin) {
		return false
	}
	if p.Frequency == "interval_hours" {
		hours := p.IntervalHours
		if hours <= 0 {
			hours = 24
		}
		if lastRun.IsZero() {
			return true
		}
		return now.Sub(lastRun) >= time.Duration(hours)*time.Hour
	}
	exprStr, err := ToCronExpr(p)
	if err != nil {
		return false
	}
	expr, err := Parse(exprStr)
	if err != nil {
		return false
	}
	return expr.Matches(nowMin)
}
