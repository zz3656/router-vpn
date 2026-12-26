package domain

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	BytesPerGiB          = int64(1 << 30)
	MaxQuotaBytes        = int64(1 << 50) // 1024 TiB
	MaxBandwidthKbps     = 10_000_000
	MaxPricePerGBCents   = int64(1_000_000_000) // 10,000,000 CNY per GiB
	MaxRechargeAbsCents  = int64(100_000_000_000)
	DefaultBillingTZName = "Asia/Shanghai"
)

func BillingLocation() *time.Location {
	name := strings.TrimSpace(os.Getenv("ROUTER_VPN_BILLING_TZ"))
	if name == "" {
		name = DefaultBillingTZName
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.Local
}

func BillingTimezoneName() string {
	if loc := BillingLocation(); loc != nil {
		return loc.String()
	}
	return DefaultBillingTZName
}

func NormalizeCycleMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "custom":
		return "custom"
	case "none", "package", "total", "forever":
		return "none"
	case "week", "weekly":
		return "week"
	case "quarter", "quarterly":
		return "quarter"
	case "year", "yearly", "annual":
		return "year"
	default:
		return "month"
	}
}

func ValidCycleDate(value string) bool {
	if len(value) != len("2006-01-02") {
		return false
	}
	_, err := time.ParseInLocation("2006-01-02", value, BillingLocation())
	return err == nil
}

func BillingToday() string {
	return time.Now().In(BillingLocation()).Format("2006-01-02")
}

func BillingPeriod(u User, now time.Time) (key string, start, end time.Time) {
	mode := NormalizeCycleMode(u.CycleMode)
	if mode == "none" {
		return "total", time.Time{}, time.Time{}
	}
	loc := BillingLocation()
	now = now.In(loc)
	if mode == "custom" && u.CycleDays > 0 {
		anchor, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(u.CycleAnchor), loc)
		if err == nil {
			if now.Before(anchor) {
				anchor = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
			}
			elapsedDays := int64(now.Sub(anchor).Hours() / 24)
			if elapsedDays < 0 {
				elapsedDays = 0
			}
			days := int64(u.CycleDays)
			idx := elapsedDays / days
			start = anchor.AddDate(0, 0, int(idx*days))
			end = start.AddDate(0, 0, u.CycleDays)
			return "custom:" + start.Format("2006-01-02"), start, end
		}
	}
	if mode == "year" {
		start = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, loc)
		end = start.AddDate(1, 0, 0)
		return fmt.Sprintf("year:%04d", now.Year()), start, end
	}
	if mode == "quarter" {
		q := (int(now.Month()) - 1) / 3 // 0..3, calendar quarter
		start = time.Date(now.Year(), time.Month(q*3+1), 1, 0, 0, 0, 0, loc)
		end = start.AddDate(0, 3, 0)
		return fmt.Sprintf("quarter:%04d-Q%d", now.Year(), q+1), start, end
	}
	if mode == "week" {
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		offset := (int(day.Weekday()) + 6) % 7 // Monday = 0
		start = day.AddDate(0, 0, -offset)
		end = start.AddDate(0, 0, 7)
		isoYear, isoWeek := start.ISOWeek()
		return fmt.Sprintf("week:%04d-W%02d", isoYear, isoWeek), start, end
	}
	start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	end = start.AddDate(0, 1, 0)
	return "month:" + start.Format("2006-01"), start, end
}

func UsageCostCents(totalBytes, pricePerGBCents int64) int64 {
	if totalBytes <= 0 || pricePerGBCents <= 0 {
		return 0
	}
	q := totalBytes / BytesPerGiB
	r := totalBytes % BytesPerGiB
	cost := q * pricePerGBCents
	if r > 0 {
		cost += (r*pricePerGBCents + BytesPerGiB - 1) / BytesPerGiB
	}
	return cost
}

func HumanBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GiB", float64(n)/float64(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

type BillingRuleInput struct {
	Name            string `json:"name"`
	Description     string `json:"description"`
	QuotaBytes      int64  `json:"quota_bytes"`
	CycleMode       string `json:"cycle_mode"`
	CycleDays       int    `json:"cycle_days"`
	UploadKbps      int    `json:"upload_kbps"`
	DownloadKbps    int    `json:"download_kbps"`
	PricePerGBCents int64  `json:"price_per_gb_cents"`
}

func ValidateBillingRule(in BillingRuleInput) (BillingRuleInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 40 {
		return in, errors.New("规则名称格式错误：需要 1 到 40 个字符")
	}
	in.Description = strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(in.Description) > 200 {
		return in, errors.New("规则备注不能超过 200 个字符")
	}
	if in.QuotaBytes < 0 || in.QuotaBytes > MaxQuotaBytes {
		return in, errors.New("流量配额格式错误：需要 0 到 1024 TB 之间的字节数")
	}
	mode := strings.ToLower(strings.TrimSpace(in.CycleMode))
	if mode == "" {
		mode = "month"
	}
	if mode != "month" && mode != "custom" && mode != "none" && mode != "package" && mode != "week" && mode != "quarter" && mode != "year" {
		return in, errors.New("套餐周期格式错误：流量套餐用 none，周期套餐可用 week/quarter/month/year 或 custom")
	}
	mode = NormalizeCycleMode(mode)
	in.CycleMode = mode
	if mode == "custom" {
		if in.CycleDays < 1 || in.CycleDays > 366 {
			return in, errors.New("自定义周期必须设置 1 到 366 天")
		}
	} else {
		in.CycleDays = 0
	}
	if in.UploadKbps < 0 || in.UploadKbps > MaxBandwidthKbps {
		return in, errors.New("上行带宽限制格式错误：需要 0 到 10000000 kbit/s")
	}
	if in.DownloadKbps < 0 || in.DownloadKbps > MaxBandwidthKbps {
		return in, errors.New("下行带宽限制格式错误：需要 0 到 10000000 kbit/s")
	}
	if in.PricePerGBCents < 0 || in.PricePerGBCents > MaxPricePerGBCents {
		return in, errors.New("流量单价格式错误：需要 0 到 10000000 元/GB")
	}
	return in, nil
}

func ApplyBillingRuleToUser(u *User, rule BillingRule, resetAnchor bool) {
	u.BillingRuleID = rule.ID
	u.QuotaBytes = rule.QuotaBytes
	u.UploadKbps = rule.UploadKbps
	u.DownloadKbps = rule.DownloadKbps
	u.PricePerGBCents = rule.PricePerGBCents
	switch NormalizeCycleMode(rule.CycleMode) {
	case "custom":
		u.CycleMode = "custom"
		u.CycleDays = rule.CycleDays
		if resetAnchor || !ValidCycleDate(strings.TrimSpace(u.CycleAnchor)) {
			u.CycleAnchor = BillingToday()
		}
	case "none":
		u.CycleMode = "none"
		u.CycleDays = 0
		u.CycleAnchor = ""
	default:
		mode := NormalizeCycleMode(rule.CycleMode)
		if mode != "month" && mode != "week" && mode != "quarter" && mode != "year" {
			mode = "month"
		}
		u.CycleMode = mode
		u.CycleDays = 0
		u.CycleAnchor = ""
	}
}
