package lottery

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"
)

func TestIssueSettlementScopeAndStats(t *testing.T) {
	setupImportTicketTestDB(t)
	owner, other := uuid.New(), uuid.New()
	official, err := parseWelfareDraw([]byte(welfareFixture), "2026060")
	if err != nil {
		t.Fatal(err)
	}
	draw := model.DrawResult{LotteryCode: "ssq", Issue: "2026060", RedNumbers: "01,02,03,04,05,06", BlueNumbers: "07", Official: official, VerificationStatus: "mismatch", Source: "jisuapi"}
	if err := db.DB.Create(&draw).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, chinaStandardTime)
	create := func(user uuid.UUID, reds, blue string) model.Ticket {
		ticket := model.Ticket{UserID: &user, LotteryCode: "ssq", Issue: draw.Issue, Status: TicketStatusNotWon, CostAmount: 4, PurchasedAt: now, Entries: []model.TicketEntry{{RedNumbers: reds, BlueNumbers: blue, Multiple: 2}}}
		if err := db.DB.Create(&ticket).Error; err != nil {
			t.Fatal(err)
		}
		if err := EvaluateTicket(ticket.Id.String()); err != nil {
			t.Fatal(err)
		}
		return ticket
	}
	first := create(owner, "01,02,03,07,09,10", "12")
	create(owner, official.RedNumbers, official.BlueNumbers)
	foreign := create(other, official.RedNumbers, official.BlueNumbers)
	recommendation := model.Recommendation{UserID: &owner, LotteryCode: "ssq", Issue: draw.Issue, Entries: []model.RecommendationEntry{{RedNumbers: official.RedNumbers, BlueNumbers: official.BlueNumbers}}}
	if err := db.DB.Create(&recommendation).Error; err != nil {
		t.Fatal(err)
	}
	apply := SettlementRequest{Source: "official", CheckedAt: &official.CheckedAt, TicketID: &first.Id}
	result, err := SetIssueSettlement(owner.String(), draw.Id, apply)
	if err != nil {
		t.Fatal(err)
	}
	if result.TicketCount != 2 || result.RecommendationCount != 1 || result.Draw.Settlement == nil || result.Ticket.DrawBlueNumbers != "11" || result.Ticket.PrizeAmount != 10 || result.Ticket.Entries[0].PrizeName != "福运奖" {
		t.Fatalf("官方结算错误 %+v", result)
	}
	checkStats := func(won int, prize float64) {
		t.Helper()
		stats := loadDashboardStats("", owner.String())
		if stats.WonTickets != won || stats.TotalPrize != prize || stats.TotalCost != 8 {
			t.Fatalf("统计错误 %+v", stats)
		}
		trend, err := buildDashboardTrend(owner.String(), DashboardTrendRange30Days, now)
		if err != nil {
			t.Fatal(err)
		}
		point := trendPointByDate(t, trend.Items, "2026-07-24")
		if point.WonTickets != won || point.TotalPrize != prize {
			t.Fatalf("趋势错误 %+v", point)
		}
	}
	checkStats(2, 11004038)
	if stats := loadDashboardStats("", other.String()); stats.WonTickets != 0 || stats.TotalPrize != 0 {
		t.Fatal("影响其他账号")
	}
	if err := settleByIssue("ssq", draw.Issue); err != nil {
		t.Fatal(err)
	}
	checkStats(2, 11004038)
	rec, err := GetRecommendationDetail("ssq", recommendation.Id.String(), owner.String())
	if err != nil || rec.PrizeAmount != 5502014 || rec.DrawBlueNumbers != "11" || rec.WinningCount != 1 {
		t.Fatalf("推荐未更新 %v %+v", err, rec)
	}
	page, err := QueryDrawResults(DrawQueryOptions{UserID: other.String()})
	if err != nil || page.Items[0].Settlement != nil || page.Items[0].BlueNumbers != "07" {
		t.Fatal("修改了共享开奖或泄露其他用户选择")
	}
	official.CheckedAt = official.CheckedAt.Add(time.Hour)
	official.Prizes["一等奖"] = model.OfficialPrize{SingleBonus: 1, WinnerCount: 1}
	if err := db.DB.Save(&draw).Error; err != nil {
		t.Fatal(err)
	}
	if err := settleByIssue("ssq", draw.Issue); err != nil {
		t.Fatal(err)
	}
	checkStats(2, 11004038)
	page, err = QueryDrawResults(DrawQueryOptions{UserID: owner.String()})
	if err != nil || !page.Items[0].Settlement.Changed {
		t.Fatal("应显示新版公告")
	}
	apply.CheckedAt = &result.Ticket.Official.CheckedAt
	if _, err := SetIssueSettlement(owner.String(), draw.Id, apply); !errors.Is(err, ErrSettlementConflict) {
		t.Fatal("未拦截过期公告")
	}
	apply.CheckedAt = &official.CheckedAt
	if _, err := SetIssueSettlement(owner.String(), draw.Id, apply); err != nil {
		t.Fatal(err)
	}
	checkStats(2, 12)
	if _, err := SetIssueSettlement(owner.String(), draw.Id, SettlementRequest{Source: "jisuapi", TicketID: &foreign.Id}); err == nil {
		t.Fatal("不得跨用户修改票据")
	}
	checkStats(2, 12)
	restored, err := SetIssueSettlement(owner.String(), draw.Id, SettlementRequest{Source: "jisuapi", TicketID: &first.Id})
	if err != nil || restored.Ticket.DrawBlueNumbers != "07" || restored.Ticket.Settlement != nil || restored.Ticket.Entries[0].IsWinning || restored.Ticket.Entries[0].PrizeAmount != 0 {
		t.Fatalf("恢复接口错误 %v %+v", err, restored)
	}
	checkStats(0, 0)
}

func TestIssueSettlementMissingBonusRollsBack(t *testing.T) {
	setupImportTicketTestDB(t)
	owner := uuid.New()
	official, err := parseSportsDraw([]byte(sportsFixture), "2026060")
	if err != nil {
		t.Fatal(err)
	}
	extra := official.Prizes["一等奖(追加)"]
	delete(official.Prizes, "一等奖(追加)")
	draw := model.DrawResult{LotteryCode: "dlt", Issue: "2026060", RedNumbers: "01,02,03,04,05", BlueNumbers: "07,08", Official: official, VerificationStatus: "mismatch"}
	if err := db.DB.Create(&draw).Error; err != nil {
		t.Fatal(err)
	}
	ticket := model.Ticket{UserID: &owner, LotteryCode: "dlt", Issue: "26060", Status: TicketStatusNotWon, Entries: []model.TicketEntry{
		{RedNumbers: official.RedNumbers, BlueNumbers: official.BlueNumbers, Multiple: 1},
		{RedNumbers: official.RedNumbers, BlueNumbers: official.BlueNumbers, Multiple: 3, IsAdditional: true},
	}}
	if err := db.DB.Create(&ticket).Error; err != nil {
		t.Fatal(err)
	}
	request := SettlementRequest{Source: "official", CheckedAt: &official.CheckedAt, TicketID: &ticket.Id}
	if _, err := SetIssueSettlement(owner.String(), draw.Id, request); !errors.Is(err, errMissingBonus) {
		t.Fatal("追加奖金缺失应拒绝结算", err)
	}
	current, err := GetTicketDetail(ticket.Id.String(), owner.String())
	if err != nil || current.Settlement != nil || current.Entries[0].IsWinning || current.PrizeAmount != 0 {
		t.Fatal("未完整回滚", err)
	}
	official.RefreshFailed = true
	if err := db.DB.Save(&draw).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := SetIssueSettlement(owner.String(), draw.Id, request); !errors.Is(err, ErrSettlementConflict) || errors.Is(err, errMissingBonus) {
		t.Fatal("官方刷新失败后不能采用旧公告", err)
	}
	official.RefreshFailed = false
	official.Prizes["一等奖(追加)"] = extra
	if err := db.DB.Save(&draw).Error; err != nil {
		t.Fatal(err)
	}
	result, err := SetIssueSettlement(owner.String(), draw.Id, request)
	if err != nil || result.Ticket.PrizeAmount != 2645502+3*(2645502+2116402) {
		t.Fatal("大乐透追加及倍数错误", err)
	}
}
