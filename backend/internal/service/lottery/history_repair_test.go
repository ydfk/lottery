package lottery

import (
	"fmt"
	"strings"
	"testing"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/config"
	"go-fiber-starter/pkg/db"

	"github.com/google/uuid"
)

func setupHistoryRepair(t *testing.T) Definition {
	t.Helper()
	setupImportTicketTestDB(t)
	config.Current.Lotteries[0].DrawSchedule = config.LotteryDrawScheduleConfig{
		Weekdays: []int{0, 2, 4}, Time: "21:30", AnchorIssue: "2026031", AnchorDate: "2026-03-22",
	}
	for _, stmt := range []string{
		"CREATE UNIQUE INDEX ticket_test ON tickets(user_id,lottery_code,issue,entry_signature)",
		"CREATE UNIQUE INDEX rec_test ON recommendations(user_id,lottery_code,issue) WHERE historical_duplicate = false",
	} {
		if err := db.DB.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	definition, _ := GetDefinition("ssq")
	return definition
}

func legacyDraw(t *testing.T, stored, actual, day, blue string) model.DrawResult {
	t.Helper()
	reds := "05,07,15,18,27,32"
	if blue == "07" {
		reds = "01,02,03,04,05,06"
	}
	draw := model.DrawResult{
		LotteryCode: "ssq", Issue: stored, Source: "jisuapi", DrawDate: parseDrawDate(day),
		RedNumbers: reds, BlueNumbers: blue,
		RawPayload:         fmt.Sprintf(`{"issueno":"%s","opendate":"%s","number":"%s","blue":"%s"}`, actual, day, strings.ReplaceAll(reds, ",", " "), blue),
		VerificationStatus: verificationMismatch, Official: &model.OfficialDraw{BlueNumbers: "16"},
		PrizeDetails: []model.DrawPrize{{PrizeName: "一等奖", SingleBonus: 100000}},
	}
	if err := db.DB.Create(&draw).Error; err != nil {
		t.Fatal(err)
	}
	return draw
}

func TestHistoryRepairChainRecalculatesAndIsIdempotent(t *testing.T) {
	definition := setupHistoryRepair(t)
	owner, other := uuid.New(), uuid.New()
	last := legacyDraw(t, "2026152", "2026150", "2026-12-29", "03")
	earlier := legacyDraw(t, "2026150", "2026148", "2026-12-24", "07")
	// 旧期号与另一条错位记录的目标期号重叠，同一账号连续两期购买相同号码。
	signature := "same"
	for _, draw := range []model.DrawResult{last, earlier} {
		rec := model.Recommendation{UserID: &owner, LotteryCode: "ssq", Issue: draw.Issue, DrawDate: &draw.DrawDate,
			PrizeAmount: 99, Entries: []model.RecommendationEntry{{RedNumbers: last.RedNumbers, BlueNumbers: "03"}}}
		if err := db.DB.Create(&rec).Error; err != nil {
			t.Fatal(err)
		}
		ticket := model.Ticket{UserID: &owner, LotteryCode: "ssq", Issue: draw.Issue, EntrySignature: &signature, RecommendationID: &rec.Id,
			Status: TicketStatusWon, PrizeAmount: 99, CostAmount: 4, PurchasedAt: draw.DrawDate,
			Entries: []model.TicketEntry{{RedNumbers: last.RedNumbers, BlueNumbers: "03", Multiple: 2}}}
		if err := db.DB.Create(&ticket).Error; err != nil {
			t.Fatal(err)
		}
	}
	// 已按正确期号录入的票据留在原期，并保留该账号手动确认的官方奖金。
	saved := model.IssueSettlement{UserID: other, LotteryCode: "ssq", Issue: "2026150", Official: model.OfficialDraw{
		RedNumbers: last.RedNumbers, BlueNumbers: "03", Prizes: map[string]model.OfficialPrize{"一等奖": {SingleBonus: 12345}},
	}}
	if err := db.DB.Create(&saved).Error; err != nil {
		t.Fatal(err)
	}
	manual := model.Ticket{UserID: &other, LotteryCode: "ssq", Issue: "2026150", ManualDrawDate: &last.DrawDate, Status: TicketStatusNotWon,
		Entries: []model.TicketEntry{{RedNumbers: last.RedNumbers, BlueNumbers: "03"}}}
	if err := db.DB.Create(&manual).Error; err != nil {
		t.Fatal(err)
	}
	if err := normalizeLocalScheduleDates(definition); err != nil {
		t.Fatal(err)
	}
	var checked time.Time
	for run := 0; run < 2; run++ {
		if run == 1 {
			if err := normalizeLocalScheduleDates(definition); err != nil {
				t.Fatal(err)
			}
		}
		draw, err := findSettlementDraw("ssq", "2026150")
		if err != nil || draw.Id != last.Id || draw.Official != nil || draw.VerificationStatus != "" || len(draw.PrizeDetails) != 1 {
			t.Fatalf("修复后开奖错位 %+v %v", draw, err)
		}
		var tickets []model.Ticket
		if err := db.DB.Where("user_id = ?", owner).Preload("Entries").Order("issue").Find(&tickets).Error; err != nil {
			t.Fatal(err)
		}
		if len(tickets) != 2 || tickets[0].Issue != "2026148" || tickets[0].PrizeAmount != 0 || tickets[1].Issue != "2026150" || tickets[1].PrizeAmount != 200000 || !tickets[1].Entries[0].IsWinning || tickets[1].CheckedAt == nil {
			t.Fatalf("票据未重算 %+v", tickets)
		}
		if run == 1 && !tickets[1].CheckedAt.Equal(checked) {
			t.Fatal("重启重复结算")
		}
		checked = *tickets[1].CheckedAt
		if stats := loadDashboardStats("", owner.String()); stats.TotalCost != 8 || stats.TotalPrize != 200000 || stats.WonTickets != 1 || stats.TotalTickets != 2 {
			t.Fatalf("统计异常 %+v", stats)
		}
		if stats := loadDashboardStats("", other.String()); stats.TotalPrize != 12345 {
			t.Fatalf("未保留个人官方结算 %+v", stats)
		}
		var rec model.Recommendation
		if err := db.DB.Preload("Entries").First(&rec, "id = ?", tickets[1].RecommendationID).Error; err != nil || rec.Issue != "2026150" || rec.PrizeAmount != 100000 || !rec.Entries[0].IsWinning {
			t.Fatalf("推荐未更新 %+v %v", rec, err)
		}
		trend, err := buildDashboardTrend(owner.String(), DashboardTrendRange30Days, last.DrawDate.Add(time.Hour))
		if err != nil || trendPointByDate(t, trend.Items, "2026-12-29").TotalPrize != 200000 {
			t.Fatal("趋势异常", err)
		}
	}
}

func TestHistoryRepairDuplicateAndResyncedDraw(t *testing.T) {
	for _, duplicate := range []bool{true, false} {
		t.Run(fmt.Sprintf("重复开奖=%v", duplicate), func(t *testing.T) {
			def := setupHistoryRepair(t)
			correct := legacyDraw(t, "2026150", "2026150", "2026-12-29", "03")
			if duplicate {
				legacyDraw(t, "2026152", "2026150", "2026-12-29", "03")
			}
			owner := uuid.New()
			ticket := model.Ticket{LotteryCode: "ssq", Issue: "2026152", UserID: &owner, ManualDrawDate: &correct.DrawDate, Status: TicketStatusNotWon,
				Entries: []model.TicketEntry{{RedNumbers: correct.RedNumbers, BlueNumbers: correct.BlueNumbers}}}
			if err := db.DB.Create(&ticket).Error; err != nil {
				t.Fatal(err)
			}
			if err := normalizeLocalScheduleDates(def); err != nil {
				t.Fatal(err)
			}
			updated := querySingleTicketByUser(t, owner.String())
			if updated.Issue != "2026150" || updated.PrizeAmount != 100000 || updated.Status != TicketStatusWon {
				t.Fatalf("补拉后未正确改号和重算 %+v", updated)
			}
			var draws []model.DrawResult
			if err := db.DB.Preload("PrizeDetails").Find(&draws).Error; err != nil || len(draws) != 1 || draws[0].Id != correct.Id || len(draws[0].PrizeDetails) != 1 || draws[0].Official == nil {
				t.Fatalf("重复开奖处理异常 %+v %v", draws, err)
			}
		})
	}
}

func TestHistoryRepairConflictRollback(t *testing.T) {
	def := setupHistoryRepair(t)
	draw := legacyDraw(t, "2026152", "2026150", "2026-12-29", "03")
	owner := uuid.New()
	signature := "duplicate"
	for _, issue := range []string{"2026150", "2026152"} {
		ticket := model.Ticket{LotteryCode: "ssq", UserID: &owner, Issue: issue, EntrySignature: &signature, ManualDrawDate: &draw.DrawDate, PrizeAmount: 25, Status: TicketStatusWon}
		if err := db.DB.Create(&ticket).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := normalizeLocalScheduleDates(def); err != nil {
		t.Fatal(err)
	}
	stale, err := findSettlementDraw("ssq", "2026152")
	if err != nil || stale.Id != draw.Id || stale.VerificationStatus != verificationMismatch || !strings.Contains(stale.VerificationMessage, "未自动迁移") || stale.Official == nil || !stale.Official.RefreshFailed {
		t.Fatalf("冲突必须回滚并标注 %+v %v", stale, err)
	}
	if stats := loadDashboardStats("", owner.String()); stats.TotalTickets != 2 || stats.TotalPrize != 50 {
		t.Fatal("部分写入", stats)
	}
}

func TestHistoryRepairDLTAliasesAndMissingDates(t *testing.T) {
	setupHistoryRepair(t)
	def, _ := GetDefinition("dlt")
	def.DrawSchedule = DrawScheduleSettings{Weekdays: []int{1, 3, 6}, Time: "21:30", AnchorIssue: "2026030", AnchorDate: "2026-03-23"}
	day := parseDrawDate("2026-10-05")
	draw := model.DrawResult{LotteryCode: "dlt", Issue: "26114", DrawDate: day, RedNumbers: "01,02,03,04,05", BlueNumbers: "06,07",
		RawPayload:   `{"issueno":"26113","opendate":"2026-10-05","number":"01 02 03 04 05","refernumber":"06 07"}`,
		PrizeDetails: []model.DrawPrize{{PrizeName: "一等奖", SingleBonus: 1000}}}
	if err := db.DB.Create(&draw).Error; err != nil {
		t.Fatal(err)
	}
	for _, date := range []*time.Time{&day, nil} {
		ticket := model.Ticket{LotteryCode: "dlt", Issue: "2026114", ManualDrawDate: date, Status: TicketStatusWon, PrizeAmount: 10,
			Entries: []model.TicketEntry{{RedNumbers: draw.RedNumbers, BlueNumbers: draw.BlueNumbers, Multiple: 2, IsAdditional: true, IsWinning: true, PrizeAmount: 10}}}
		if err := db.DB.Create(&ticket).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := normalizeLocalScheduleDates(def); err != nil {
		t.Fatal(err)
	}
	var tickets []model.Ticket
	if err := db.DB.Preload("Entries").Order("issue").Find(&tickets).Error; err != nil {
		t.Fatal(err)
	}
	if len(tickets) != 2 || tickets[0].Issue != "2026113" || tickets[0].PrizeAmount != 3600 || tickets[1].Issue != "2026114" || tickets[1].Status != TicketStatusPending || tickets[1].PrizeAmount != 0 || tickets[1].Entries[0].IsWinning {
		t.Fatalf("大乐透短期号或待开奖恢复失败 %+v", tickets)
	}
}

func TestHistoryRepairRollbackOnSettlementFailure(t *testing.T) {
	def := setupHistoryRepair(t)
	draw := legacyDraw(t, "2026152", "2026150", "2026-12-29", "03")
	owner := uuid.New()
	ticket := model.Ticket{LotteryCode: "ssq", Issue: draw.Issue, UserID: &owner, ManualDrawDate: &draw.DrawDate, PrizeAmount: 123,
		Entries: []model.TicketEntry{{RedNumbers: draw.RedNumbers, BlueNumbers: draw.BlueNumbers}}}
	if err := db.DB.Create(&ticket).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Exec("CREATE TRIGGER fail_settlement BEFORE UPDATE OF prize_amount ON tickets BEGIN SELECT RAISE(ABORT, '模拟失败'); END").Error; err != nil {
		t.Fatal(err)
	}
	if err := normalizeLocalScheduleDates(def); err == nil || !strings.Contains(err.Error(), "模拟失败") {
		t.Fatal("未正确报告重算失败", err)
	}
	original, err := findSettlementDraw("ssq", draw.Issue)
	unchanged := querySingleTicketByUser(t, owner.String())
	if err != nil || original.Official == nil || unchanged.Issue != draw.Issue || unchanged.PrizeAmount != 123 {
		t.Fatal("重算失败时未回滚")
	}
}

func TestHistoryRepairNumericIssueAndInvalidNumbers(t *testing.T) {
	def := setupHistoryRepair(t)
	draw := legacyDraw(t, "2026152", "2026150", "2026-12-29", "03")
	draw.RawPayload = `{"issueno":2026150,"opendate":"2026-12-29","number":"05 07 15 18 27 32","blue":"16"}`
	if providerIssue(draw) != "2026150" || historicalIssue(def, draw) != "" {
		t.Fatal("原始号码不同不能自动迁移")
	}
	draw.RawPayload = `{"issueno":2026150}`
	if historicalIssue(def, draw) != "2026150" {
		t.Fatal("原始数字期号应与已有日期和休市日历交叉核实")
	}
}

func TestHistoryRepairDLTRecommendationCollision(t *testing.T) {
	setupHistoryRepair(t)
	def, _ := GetDefinition("dlt")
	def.DrawSchedule = DrawScheduleSettings{Weekdays: []int{1, 3, 6}, Time: "21:30", AnchorIssue: "2026030", AnchorDate: "2026-03-23"}
	owner := uuid.New()
	for n := 113; n <= 149; n++ {
		to, from := fmt.Sprintf("2026%03d", n), fmt.Sprintf("2026%03d", n+1)
		day, ok, err := resolveLocalDrawByIssue(def, to)
		if err != nil || !ok {
			t.Fatal("排期异常", err)
		}
		draw := model.DrawResult{LotteryCode: "dlt", Issue: from, DrawDate: day, RedNumbers: "01,02,03,04,05", BlueNumbers: "06,07",
			RawPayload: fmt.Sprintf(`{"issueno":"%s","opendate":"%s","number":"01 02 03 04 05","refernumber":"06 07"}`, to[2:], day.Format(time.DateOnly))}
		if n == 140 {
			continue
		}
		if n == 113 || n == 141 {
			if err := db.DB.Create(&model.Recommendation{LotteryCode: "dlt", Issue: to, UserID: &owner, DrawDate: &day}).Error; err != nil {
				t.Fatal(err)
			}
			if n == 141 {
				existing := draw
				existing.Issue = to
				if err := db.DB.Create(&existing).Error; err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := db.DB.Create(&draw).Error; err != nil {
			t.Fatal(err)
		}
		rec := model.Recommendation{LotteryCode: "dlt", Issue: from, UserID: &owner, DrawDate: &day, Entries: []model.RecommendationEntry{{RedNumbers: "11,12,13,14,15", BlueNumbers: "06,07"}}}
		if err := db.DB.Create(&rec).Error; err != nil {
			t.Fatal(err)
		}
		ticket := model.Ticket{UserID: &owner, LotteryCode: "dlt", Issue: from, RecommendationID: &rec.Id, Entries: []model.TicketEntry{{RedNumbers: "11,12,13,14,15", BlueNumbers: "06,07", Multiple: 3}}}
		if err := db.DB.Create(&ticket).Error; err != nil {
			t.Fatal(err)
		}
	}
	for run := 0; run < 2; run++ {
		if err := normalizeLocalScheduleDates(def); err != nil {
			t.Fatal(err)
		}
		var records []model.Recommendation
		if err := db.DB.Find(&records).Error; err != nil || len(records) != 38 {
			t.Fatalf("推荐丢失 %d %v", len(records), err)
		}
		var tickets []model.Ticket
		if err := db.DB.Find(&tickets).Error; err != nil || len(tickets) != 36 {
			t.Fatal("票数异常", err)
		}
		for _, ticket := range tickets {
			var rec model.Recommendation
			if err := db.DB.First(&rec, "id = ?", ticket.RecommendationID).Error; err != nil || rec.Issue != ticket.Issue || rec.PrizeAmount != 5 || ticket.PrizeAmount != 15 || ticket.Issue == "2026150" {
				t.Fatalf("推荐或票据仍错位 %+v %+v %v", ticket, rec, err)
			}
		}
		if stats := loadDashboardStats("", owner.String()); stats.TotalPrize != 540 || stats.WonTickets != 36 {
			t.Fatalf("连锁错期统计异常 %+v", stats)
		}
	}
}
