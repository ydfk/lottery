package lottery

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"
	"go-fiber-starter/pkg/logger"
)

// 财政部 2025 年第 14 号、2026 年第 30 号公告，离线环境也能正确排期。
var publishedClosures = map[int]model.MarketClosure{
	2026: {
		Year: 2026, SpringStart: "2026-02-14", SpringEnd: "2026-02-23",
		NationalStart: "2026-10-01", NationalEnd: "2026-10-04",
		NoticeURL: "https://www.mof.gov.cn/gp/xxgkml/zhs/202512/t20251225_3980248.htm",
	},
	2027: {
		Year: 2027, SpringStart: "2027-02-04", SpringEnd: "2027-02-13",
		NationalStart: "2027-10-01", NationalEnd: "2027-10-04",
		NoticeURL: "https://zhs.mof.gov.cn/zhengcefabu/202612/t20261210_4006271.htm",
	},
}

var cachedClosures sync.Map
var closureAttempts sync.Map

func marketClosure(year int) (model.MarketClosure, bool) {
	if calendar, ok := publishedClosures[year]; ok {
		return calendar, true
	}
	value, ok := cachedClosures.Load(year)
	if !ok {
		return model.MarketClosure{}, false
	}
	return value.(model.MarketClosure), true
}

func marketClosed(day time.Time) bool {
	closure, ok := marketClosure(day.Year())
	if !ok {
		return false
	}
	date := day.Format(time.DateOnly)
	return date >= closure.SpringStart && date <= closure.SpringEnd ||
		date >= closure.NationalStart && date <= closure.NationalEnd
}

func loadMarketClosures() error {
	var calendars []model.MarketClosure
	if err := db.DB.Find(&calendars).Error; err != nil {
		return err
	}
	for _, calendar := range calendars {
		cachedClosures.Store(calendar.Year, calendar)
	}
	return nil
}

// 复用官方定时核对时点。缺失时两个彩种每天合计只检查一次，12 月预取次年公告。
func refreshMarketClosures(ctx context.Context, now time.Time) {
	year := now.Year()
	if _, ok := marketClosure(year); ok {
		if now.Month() != time.December {
			return
		}
		year++
		if _, ok := marketClosure(year); ok {
			return
		}
	}
	today := now.Format(time.DateOnly)
	if previous, _ := closureAttempts.Swap(year, today); previous == today {
		return
	}
	closure, err := fetchMarketClosure(ctx, year)
	if err != nil {
		logger.Warn("未取得 %d 年彩票休市公告，继续使用已有日历: %v", year, err)
		return
	}
	if err := db.DB.Save(&closure).Error; err != nil {
		logger.Warn("保存 %d 年休市公告失败: %v", year, err)
		return
	}
	cachedClosures.Store(year, closure)
}

const noticeDirectory = "https://zhs.mof.gov.cn/zhengcefabu/"

var (
	noticeLink   = regexp.MustCompile(`<a\s+[^>]*href=["'](?:\./|https://zhs\.mof\.gov\.cn/zhengcefabu/)([0-9]{6}/t[0-9]{8}_[0-9]+\.htm)["'][^>]*>[^<]*?([0-9]{4})年彩票市场休市安排[^<]*</a>`)
	htmlTags     = regexp.MustCompile(`<[^>]*>|[\s　 ]+`)
	closureRange = regexp.MustCompile(`(春节|国庆节)([0-9]+)天[，,]休市时间为([0-9]{4})年([0-9]+)月([0-9]+)日0{1,2}[:：]00至(?:([0-9]{4})年)?([0-9]+)月([0-9]+)日24[:：]00`)
)

func fetchNoticeText(ctx context.Context, address string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	resp, err := officialClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("财政部公告 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return string(body), err
}

func fetchMarketClosure(ctx context.Context, year int) (model.MarketClosure, error) {
	var calendar model.MarketClosure
	index, err := fetchNoticeText(ctx, noticeDirectory)
	if err != nil {
		return calendar, err
	}
	for _, link := range noticeLink.FindAllStringSubmatch(index, -1) {
		if link[2] != strconv.Itoa(year) {
			continue
		}
		address := noticeDirectory + link[1]
		body, err := fetchNoticeText(ctx, address)
		if err != nil {
			return calendar, err
		}
		return parseMarketClosure(year, address, body)
	}
	return calendar, fmt.Errorf("财政部综合司目录未找到对应年份公告")
}

func parseMarketClosure(year int, address, body string) (model.MarketClosure, error) {
	calendar := model.MarketClosure{Year: year, NoticeURL: address}
	text := htmlTags.ReplaceAllString(html.UnescapeString(body), "")
	if !strings.Contains(text, strconv.Itoa(year)+"年彩票市场休市安排") {
		return calendar, fmt.Errorf("休市公告标题与年份不符")
	}
	ranges := closureRange.FindAllStringSubmatch(text, -1)
	if len(ranges) != 2 || ranges[0][1] != "春节" || ranges[1][1] != "国庆节" {
		return calendar, fmt.Errorf("休市区间不完整")
	}
	for _, fields := range ranges {
		days, _ := strconv.Atoi(fields[2])
		start, startErr := time.Parse("2006-1-2", fields[3]+"-"+fields[4]+"-"+fields[5])
		end, endErr := time.Parse("2006-1-2", fields[3]+"-"+fields[7]+"-"+fields[8])
		if startErr != nil || endErr != nil || start.Year() != year || (fields[6] != "" && fields[6] != fields[3]) ||
			days < 1 || days > 21 || !end.Equal(start.AddDate(0, 0, days-1)) {
			return calendar, fmt.Errorf("休市公告日期与天数不符")
		}
		if fields[1] == "春节" {
			calendar.SpringStart, calendar.SpringEnd = start.Format(time.DateOnly), end.Format(time.DateOnly)
		} else {
			calendar.NationalStart, calendar.NationalEnd = start.Format(time.DateOnly), end.Format(time.DateOnly)
		}
	}
	if calendar.SpringEnd >= calendar.NationalStart {
		return calendar, fmt.Errorf("休市公告日期区间重叠")
	}
	return calendar, nil
}
