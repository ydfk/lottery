package lottery

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"
)

func TestCalendarSkipsMarketClosures(t *testing.T) {
	for _, game := range []struct {
		code                                           string
		weekdays                                       []int
		anchor, anchorDate, before, after, next, first string
	}{
		{"ssq", []int{0, 2, 4}, "2026031", "2026-03-22", "2026-09-29", "2026-10-06", "2026114", "2027-01-03"},
		{"dlt", []int{1, 3, 6}, "2026030", "2026-03-23", "2026-09-30", "2026-10-05", "2026113", "2027-01-02"},
	} {
		t.Run(game.code, func(t *testing.T) {
			definition := Definition{Code: game.code, DrawSchedule: DrawScheduleSettings{
				Weekdays: game.weekdays, Time: "21:30", AnchorIssue: game.anchor, AnchorDate: game.anchorDate,
			}}
			date := func(value string) time.Time {
				day, err := time.ParseInLocation(time.DateOnly, value, time.Local)
				if err != nil {
					t.Fatal(err)
				}
				return day
			}
			for _, day := range []string{"2026-10-01", "2026-10-03", "2026-10-04"} {
				issue, next, err := buildRecommendationPlan(definition, nil, date(day))
				if err != nil || issue != game.next || next.Format(time.DateOnly) != game.after {
					t.Fatalf("休市推荐 %s %s %s %v", day, issue, next, err)
				}
				_, latest, _, err := resolveLatestLocalDraw(definition, date(day))
				if err != nil || latest.Format(time.DateOnly) != game.before {
					t.Fatalf("休市前最后期开奖 %s %v", latest, err)
				}
				if _, check, err := resolveCompensationIssue(definition, date(day)); err != nil || check {
					t.Fatal("休市期间误补偿", err)
				}
			}
			first, ok, err := resolveLocalDrawByIssue(definition, "2027001")
			if err != nil || !ok || first.Format(time.DateOnly) != game.first {
				t.Fatalf("跨年期号错误 %s %v", first, err)
			}
			schedule, _ := parseDrawSchedule(definition)
			for _, holiday := range []string{"2026-02-15", "2027-02-05"} {
				day := date(holiday)
				after, err := nextScheduledDraw(day, schedule)
				if err != nil || !after.After(day.AddDate(0, 0, 7)) || marketClosed(after) {
					t.Fatalf("未跨过春节 %s %v", after, err)
				}
				before, err := previousScheduledDraw(after, schedule)
				if err != nil || !before.Before(day) || marketClosed(before) {
					t.Fatalf("春节前日期错误 %s %v", before, err)
				}
			}
		})
	}
}

func TestMarketClosureRefreshAndCache(t *testing.T) {
	setupImportTicketTestDB(t)
	if err := db.DB.AutoMigrate(&model.MarketClosure{}); err != nil {
		t.Fatal(err)
	}
	const year = 2028
	t.Cleanup(func() { cachedClosures.Delete(year); closureAttempts.Delete(year) })
	const notice = "关于2028年彩票市场休市安排的公告<div>春节10天，休市时间为2028年1月28日0:00至2月6日24:00。</div>国庆节4天，休市时间为2028年10月1日0:00至10月4日24:00。"
	for _, invalid := range []string{strings.Replace(notice, "10天", "9天", 1), strings.Replace(notice, "2月6日", "2月36日", 1), strings.Replace(notice, "春节", "元旦", 1), strings.ReplaceAll(notice, "2028年", "2029年")} {
		if _, err := parseMarketClosure(year, "", invalid); err == nil {
			t.Fatal("不应接受无效或年份错误的公告")
		}
	}
	calls := 0
	stubOfficialPage(t, func(request *http.Request) string {
		calls++
		switch request.URL.String() {
		case noticeDirectory:
			return `<a href="https://example.com/other.htm">2028年彩票市场休市安排</a><a href="./202712/t20271210_4006271.htm" title="公告">关于2028年彩票市场休市安排的公告</a>`
		case noticeDirectory + "202712/t20271210_4006271.htm":
			if calls == 2 {
				return "未公布"
			}
			return notice
		default:
			t.Fatalf("意外的请求 %s", request.URL.Host)
			return ""
		}
	})
	when := time.Date(2027, 12, 10, 3, 30, 0, 0, time.Local)
	refreshMarketClosures(t.Context(), when)
	refreshMarketClosures(t.Context(), when.Add(5*time.Hour))
	if calls != 2 {
		t.Fatalf("同日重复请求 %d", calls)
	}
	refreshMarketClosures(t.Context(), when.AddDate(0, 0, 1))
	cachedClosures.Delete(year)
	if err := loadMarketClosures(); err != nil {
		t.Fatal(err)
	}
	refreshMarketClosures(t.Context(), when.AddDate(0, 0, 2))
	if calls != 4 || !marketClosed(time.Date(year, 2, 6, 22, 30, 0, 0, time.Local)) {
		t.Fatalf("未复用已缓存日历 %d", calls)
	}
}

func TestOfficialDatePrecedesIssue(t *testing.T) {
	day := time.Date(2026, 10, 5, 21, 30, 0, 0, time.Local)
	page := officialPage{
		"2026114": {date: "2026-10-07", draw: newOfficialDraw("中国体彩网", []int{1, 2, 3, 4, 5}, []int{6, 7})},
		"2026113": {date: "2026-10-05", draw: newOfficialDraw("中国体彩网", []int{1, 2, 3, 4, 5}, []int{8, 9})},
	}
	draw := model.DrawResult{LotteryCode: "dlt", Issue: "26114", DrawDate: day}
	if official, err := page.lookup(draw); official != nil || !isOfficialIssueConflict(err) || !strings.Contains(err.Error(), "2026113") {
		t.Fatalf("错配日期 %v", err)
	}
	delete(page, "2026113")
	if official, err := page.lookup(draw); official != nil || !isOfficialIssueConflict(err) {
		t.Fatalf("同一期号不同日期不可直接判奖 %v", err)
	}
	draw.DrawDate = day.AddDate(0, 0, 2)
	if official, err := page.lookup(draw); err != nil || official.BlueNumbers != "06,07" {
		t.Fatalf("正确期号和日期应能核对 %v", err)
	}
}

func TestMarketAndDateLive(t *testing.T) {
	if os.Getenv("LOTTERY_TEST_OFFICIAL") != "1" {
		t.Skip("需要显式开启官方渠道联调")
	}
	notice, err := fetchMarketClosure(t.Context(), 2027)
	if err != nil || notice != publishedClosures[2027] {
		t.Errorf("财政部年度公告解析失败 %+v %v", notice, err)
	}
	for _, test := range []struct{ code, issue, day string }{
		{"ssq", "2026114", "2026-10-06"},
		{"dlt", "26113", "2026-10-05"},
	} {
		day, _ := time.ParseInLocation(time.DateOnly, test.day, time.Local)
		draw, err := fetchOfficialDraw(t.Context(), model.DrawResult{LotteryCode: test.code, Issue: test.issue, DrawDate: day})
		if err != nil || len(draw.Prizes) == 0 {
			t.Errorf("%s 国庆后公告匹配失败 %v", test.code, err)
		}
	}
}

func TestDateRepairClearsPreviousFailure(t *testing.T) {
	day := time.Date(2026, 12, 29, 21, 30, 0, 0, time.Local)
	draw := model.DrawResult{
		DrawDate: day, VerificationAttempt: &day,
		VerificationStatus: verificationMismatch, VerificationMessage: "期号不符",
	}
	updateDrawDate(&draw, day.Add(time.Minute))
	if draw.VerificationStatus != verificationMismatch {
		t.Fatal("同一开奖日调整时间不应清空差异")
	}
	updateDrawDate(&draw, day.AddDate(0, 0, -2))
	if draw.VerificationStatus != "" || draw.VerificationMessage != "" || draw.VerificationAttempt != nil {
		t.Fatal("更改开奖日后应清除无快照的旧错误")
	}
}

func TestDateRepairRequiresFreshOfficialVerification(t *testing.T) {
	setupImportTicketTestDB(t)
	definition, err := GetDefinition("ssq")
	if err != nil {
		t.Fatal(err)
	}
	definition.DrawSchedule.Weekdays = []int{0, 2, 4}
	official, err := parseWelfareDraw([]byte(welfareFixture), "2026060")
	if err != nil {
		t.Fatal(err)
	}
	draw := model.DrawResult{
		LotteryCode: "ssq", Issue: "2026060", DrawDate: time.Date(2026, 5, 26, 21, 15, 0, 0, time.Local),
		RawPayload: `{"issueno":"2026060","opendate":"2026-05-28"}`,
		Official:   official, VerificationStatus: verificationMatched, VerificationAttempt: &official.CheckedAt,
	}
	if err := db.DB.Create(&draw).Error; err != nil {
		t.Fatal(err)
	}
	if err := normalizeDrawResultDates(db.DB, definition); err != nil {
		t.Fatal(err)
	}
	updated, err := findSettlementDraw(draw.LotteryCode, draw.Issue)
	if err != nil || updated.DrawDate.Format(time.DateOnly) != "2026-05-28" || updated.Official == nil || !updated.Official.RefreshFailed || updated.VerificationStatus != "" || updated.VerificationAttempt != nil {
		t.Fatalf("更正开奖日必须使旧核对结论失效 %+v %v", updated, err)
	}
	if _, err := SetIssueSettlement("c682e4a4-68a5-4343-b971-3a1e8b555733", draw.Id, SettlementRequest{Source: "official", CheckedAt: &official.CheckedAt}); err == nil {
		t.Fatal("不能用旧日期快照结算")
	}
}
