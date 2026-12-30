package lottery

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/config"
	"go-fiber-starter/pkg/db"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"github.com/spf13/viper"
)

func TestOfficialSchedule(t *testing.T) {
	previous := config.Current
	t.Cleanup(func() { config.Current = previous })
	settings := viper.New()
	settings.SetConfigFile("../../../config/config.yaml")
	if err := settings.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	var defaults config.Config
	if err := settings.Unmarshal(&defaults); err != nil {
		t.Fatal(err)
	}
	config.Current = defaults
	entries := func() []cron.Entry {
		scheduler := cron.New(cron.WithSeconds())
		registerOfficialJobs(t.Context(), scheduler)
		return scheduler.Entries()
	}
	jobs := entries()
	if len(jobs) != 2 {
		t.Fatalf("两个彩种各需一个核对计划，得到 %d 个", len(jobs))
	}
	start := time.Date(2026, 7, 24, 3, 30, 0, 0, chinaStandardTime)
	for _, job := range jobs {
		morning := job.Schedule.Next(start)
		evening := job.Schedule.Next(morning)
		if !morning.Equal(start.Add(5*time.Hour)) || !evening.Equal(start.Add(19*time.Hour)) || !job.Schedule.Next(evening).Equal(start.AddDate(0, 0, 1)) {
			t.Fatal("默认计划应从 03:30 到 08:30、22:30 再到次日 03:30")
		}
	}

	config.Current = config.Config{Lotteries: []config.LotteryConfig{
		{Code: "ssq", Enabled: true, OfficialVerification: &config.OfficialVerificationConfig{Enabled: true, Cron: "0 45 23 * * *"}},
		{Code: "dlt", Enabled: true, OfficialVerification: &config.OfficialVerificationConfig{Enabled: false, Cron: "0 30 3,8,22 * * *"}},
	}}
	jobs = entries()
	if !hasScheduledLotteries() || len(jobs) != 1 || !jobs[0].Schedule.Next(start).Equal(start.Add(20*time.Hour+15*time.Minute)) {
		t.Fatal("官方计划应可单独启用并自定义时间")
	}
	ssq := &config.Current.Lotteries[0]
	ssq.OfficialVerification.Enabled = false
	if hasScheduledLotteries() || len(entries()) != 0 {
		t.Fatal("关闭后不应注册任务")
	}
	ssq.Sync.Enabled = true
	if len(entries()) != 0 {
		t.Fatal("开启极速同步不应覆盖显式关闭的核对计划")
	}
	ssq.OfficialVerification = nil
	jobs = entries()
	if len(jobs) != 1 || !jobs[0].Schedule.Next(start).Equal(start.Add(5*time.Hour)) {
		t.Fatal("旧配置应沿用同步开关并使用默认时间")
	}
}

func TestOfficialRequestsOnlyOnScheduleOrManualCheck(t *testing.T) {
	setupImportTicketTestDB(t)
	if err := db.DB.AutoMigrate(&model.LotteryType{}); err != nil {
		t.Fatal(err)
	}
	config.Current.Lotteries[0].DrawSchedule.Weekdays = []int{0, 2, 4}
	config.Current.Lotteries[1].DrawSchedule.Weekdays = []int{1, 3, 6}
	if err := SeedLotteryTypes(); err != nil {
		t.Fatal(err)
	}
	jisu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"status":0,"result":{"issueno":"2026060","opendate":"2026-05-28","number":"01 02 03 04 05 06","blue":"07"}}`)
	}))
	defer jisu.Close()
	config.Current.Jisu = config.JisuConfig{BaseURL: jisu.URL, AppKey: "test"}
	previous := officialClient
	t.Cleanup(func() { officialClient = previous })
	calls := map[string]int{}
	officialClient = &http.Client{Transport: officialTransport(func(r *http.Request) (*http.Response, error) {
		calls[r.URL.Host]++
		body := strings.Replace(welfareFixture, `"name":`, `"date":"2026-05-28(四)","name":`, 1)
		if r.URL.Host == "webapi.sporttery.cn" {
			body = strings.Replace(sportsFixture, `"lotteryGameNum":`, `"lotteryDrawTime":"2026-05-27","lotteryGameNum":`, 1)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}

	ctx := t.Context()
	result, err := SyncDrawIssue(ctx, "ssq", "2026060")
	if err != nil || result.Draw == nil || result.Draw.Official != nil {
		t.Fatalf("同步应只返回本地数据 %v", err)
	}
	owner := uuid.New()
	ticket := model.Ticket{UserID: &owner, LotteryCode: "ssq", Issue: result.Issue, Entries: []model.TicketEntry{{RedNumbers: "01,02,03,04,05,06", BlueNumbers: "08", Multiple: 1}}}
	if err := db.DB.Create(&ticket).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := RecheckTicket(ctx, ticket.Id.String(), "ssq", owner.String()); err != nil || len(calls) != 0 {
		t.Fatalf("极速同步和重判不得请求官网 %v %v", calls, err)
	}

	evening := time.Date(2026, 5, 28, 22, 30, 0, 0, time.Local)
	for _, draw := range []model.DrawResult{
		{LotteryCode: "ssq", Issue: "2026059", DrawDate: evening.AddDate(0, 0, -2)},
		{LotteryCode: "dlt", Issue: "2026060", DrawDate: evening.AddDate(0, 0, -1)},
	} {
		if err := db.DB.Create(&draw).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := verifyScheduledDraw(ctx, "ssq", evening); err != nil {
		t.Fatal(err)
	}
	if err := verifyScheduledDraw(ctx, "dlt", evening.AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}
	if calls["www.cwl.gov.cn"] != 1 || calls["webapi.sporttery.cn"] != 1 {
		t.Fatalf("每个彩种每轮至多核对一期 %v", calls)
	}
	result, err = SyncLatestDraw(ctx, "ssq", "")
	if err != nil || result.Draw == nil || result.Draw.Official == nil || calls["www.cwl.gov.cn"] != 1 {
		t.Fatalf("重新同步应复用最新一期的快照 %v %v", calls, err)
	}
	// 重同步把 verification_attempt 清空，差异结论仍须保留，不能转而扫描旧期。
	if err := verifyScheduledDraw(ctx, "ssq", evening.Add(10*time.Hour)); err != nil || calls["www.cwl.gov.cn"] != 1 {
		t.Fatalf("08:30 不应重复请求已有差异的记录或更早的历史期 %v %v", calls, err)
	}
	if _, err := VerifyDraw(ctx, result.Draw.Id); err != nil || calls["www.cwl.gov.cn"] != 2 {
		t.Fatalf("手动核对应立即请求官网 %v %v", calls, err)
	}
}

func TestOfficialCompensationOnlyChecksUnfinishedPreviousDay(t *testing.T) {
	setupImportTicketTestDB(t)
	config.Current.Lotteries[0].DrawSchedule.Weekdays = []int{0, 2, 4}
	morning := time.Date(2027, 1, 1, 8, 30, 0, 0, time.Local)
	previous := officialClient
	t.Cleanup(func() { officialClient = previous })
	requests := 0
	officialClient = &http.Client{Transport: officialTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Query().Get("dayStart") != "2026-12-31" || r.URL.Query().Get("dayEnd") != "2026-12-31" {
			t.Fatal("不应请求当天或更早的开奖")
		}
		body := strings.Replace(welfareFixture, `"name":`, `"date":"2026-12-31(四)","name":`, 1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	for _, draw := range []model.DrawResult{
		{LotteryCode: "ssq", Issue: "2026059", DrawDate: morning.AddDate(0, 0, -2)},
		{LotteryCode: "ssq", Issue: "2026061", DrawDate: normalizeDateOnly(morning)},
	} {
		if err := db.DB.Create(&draw).Error; err != nil {
			t.Fatal(err)
		}
	}
	check := func(now time.Time, expected int) {
		t.Helper()
		if err := verifyScheduledDraw(t.Context(), "ssq", now); err != nil || requests != expected {
			t.Fatalf("补偿核对请求次数 %d，预期 %d，错误 %v", requests, expected, err)
		}
	}
	check(morning, 0)
	draw := model.DrawResult{LotteryCode: "ssq", Issue: "2026060", DrawDate: morning.Add(-11 * time.Hour), RedNumbers: "07,09,10,16,22,27", BlueNumbers: "11"}
	if err := db.DB.Create(&draw).Error; err != nil {
		t.Fatal(err)
	}
	check(morning.Add(-5*time.Hour), 1)
	// 03:30 未取得完整奖级，08:30 应继续核对。
	check(morning, 2)
	for _, status := range []string{verificationMatched, verificationMismatch, verificationUnavailable, ""} {
		if err := db.DB.Model(&draw).Updates(map[string]any{"verification_status": status, "verification_attempt": nil}).Error; err != nil {
			t.Fatal(err)
		}
		expected := requests
		if status == verificationUnavailable || status == "" {
			expected++
		}
		check(morning, expected)
	}
}
