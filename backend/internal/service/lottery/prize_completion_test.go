package lottery

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"
	"gorm.io/gorm"
)

const ssq150Notice = `{"state":0,"result":[{"name":"双色球","code":"2026150","date":"2026-12-29(二)","red":"05,07,15,18,27,32","blue":"03","prizegrades":[
{"type":1,"typenum":"7","typemoney":"7791586"},
{"type":2,"typenum":"242","typemoney":"100935"},
{"type":3,"typenum":"1945","typemoney":"3000"},
{"type":4,"typenum":"96836","typemoney":"200"},
{"type":5,"typenum":"1713043","typemoney":"10"},
{"type":6,"typenum":"9835933","typemoney":"5"}]}]}`

func TestCompleteOfficialPrizesAndOutcome(t *testing.T) {
	for _, mode := range []string{"手动核对", "批量补全", "启动修复"} {
		t.Run(mode, func(t *testing.T) {
			def := setupHistoryRepair(t)
			owner, other := uuid.New(), uuid.New()
			date := time.Date(2026, 12, 29, 21, 30, 0, 0, time.Local)
			draw := model.DrawResult{LotteryCode: "ssq", Issue: "2026150", DrawDate: date, RedNumbers: "05,07,15,18,27,32", BlueNumbers: "03", Source: "jisuapi", RawPayload: `{"issueno":"2026150","opendate":"2026-12-29"}`}
			if mode == "启动修复" {
				official, err := parseWelfareDraw([]byte(ssq150Notice), draw.Issue)
				if err != nil {
					t.Fatal(err)
				}
				draw.Official = official
				draw.VerificationStatus = compareOfficial(draw, official)
			}
			if err := db.DB.Create(&draw).Error; err != nil {
				t.Fatal(err)
			}
			buy := func(user uuid.UUID, reds, blue string) model.Ticket {
				ticket := model.Ticket{UserID: &user, LotteryCode: "ssq", Issue: draw.Issue, Status: TicketStatusNotWon, CostAmount: 4, PurchasedAt: date,
					Entries: []model.TicketEntry{{RedNumbers: reds, BlueNumbers: blue, Multiple: 2}}}
				if err := db.DB.Create(&ticket).Error; err != nil {
					t.Fatal(err)
				}
				return ticket
			}
			win := buy(owner, draw.RedNumbers, "09")
			buy(owner, "01,02,03,04,05,06", "16")
			buy(other, "01,02,03,04,05,06", "16")
			calls := 0
			stubOfficialPage(t, func(*http.Request) string { calls++; return ssq150Notice })
			switch mode {
			case "手动核对":
				item, err := VerifyDraw(t.Context(), draw.Id)
				if err != nil {
					t.Fatal(err)
				}
				if err := AttachTicketPreview(owner.String(), win.Id, item); err != nil || item.VerifiedTicket == nil || item.VerifiedTicket.PrizeAmount != 201870 {
					t.Fatal("单票结果未刷新", err)
				}
			case "批量补全":
				counts, err := VerifyDrawBatch(t.Context(), VerificationBatch{IDs: []uuid.UUID{draw.Id}, ApplyOfficial: true}, owner.String())
				if err != nil || counts.Supplemented != 1 || counts.Partial != 0 || counts.Applied != 1 {
					t.Fatalf("批量结果 %+v %v", counts, err)
				}
			case "启动修复":
				if err := normalizeLocalScheduleDates(def); err != nil {
					t.Fatal(err)
				}
			}
			if err := normalizeLocalScheduleDates(def); err != nil {
				t.Fatal(err)
			}
			if (mode == "启动修复" && calls != 0) || calls > 1 {
				t.Fatal("重复请求官网", calls)
			}
			check := func(id string) DrawHistoryItem {
				page, err := QueryDrawResults(DrawQueryOptions{UserID: id})
				if err != nil || len(page.Items) != 1 {
					t.Fatal(err)
				}
				return page.Items[0]
			}
			item := check(owner.String())
			if item.VerificationStatus != verificationMatched || len(item.Official.SupplementedPrizes) != 6 || len(item.PrizeDetails) != 6 || item.FirstPrizeAmount != 7791586 || item.SecondPrizeAmount != 100935 || item.PrizeDetails[5].WinnerCount != 9835933 || len(item.Official.Differences) != 0 || item.RawPayload != draw.RawPayload {
				t.Fatalf("未完整补齐 %+v", item)
			}
			if item.MyResult == nil || item.MyResult.TicketCount != 2 || item.MyResult.WonCount != 1 || item.MyResult.PrizeAmount != 201870 {
				t.Fatalf("中奖汇总错误 %+v", item.MyResult)
			}
			if summary := check(other.String()).MyResult; summary.TicketCount != 1 || summary.WonCount != 0 || summary.PrizeAmount != 0 {
				t.Fatal("账号结果混用", summary)
			}
			if summary := check(uuid.NewString()).MyResult; summary.TicketCount != 0 {
				t.Fatal("未购票账号状态错误", summary)
			}
			if stats := loadDashboardStats("", owner.String()); stats.TotalPrize != 201870 || stats.WonTickets != 1 || stats.TotalCost != 8 {
				t.Fatal("中奖统计未刷新", stats)
			}
		})
	}
}

func TestMissingAndConflictingGradesCannotBeCompleted(t *testing.T) {
	draw := model.DrawResult{LotteryCode: "ssq", Issue: "2026150", RedNumbers: "05,07,15,18,27,32", BlueNumbers: "03"}
	official, err := parseWelfareDraw([]byte(ssq150Notice), draw.Issue)
	if err != nil {
		t.Fatal(err)
	}
	draw.PrizeDetails = []model.DrawPrize{{PrizeName: "一等奖", WinnerCount: 7, SingleBonus: 1}}
	if compareAndComplete(draw, official) != verificationMismatch || len(official.SupplementedPrizes) > 0 {
		t.Fatal("覆盖了金额冲突")
	}
	draw.PrizeDetails = nil
	delete(official.Prizes, "六等奖")
	if compareAndComplete(draw, official) != verificationPartial || len(official.SupplementedPrizes) > 0 {
		t.Fatal("官方奖级不完整仍标记为已补全")
	}
}

func TestStoredPrizeCompletionSkipsAmbiguousDraws(t *testing.T) {
	setupHistoryRepair(t)
	for _, issue := range []string{"26149", "2026149", "2026150"} {
		official := &model.OfficialDraw{
			RedNumbers: "01,02,03,04,05", BlueNumbers: "01,02",
			Prizes: make(map[string]model.OfficialPrize),
		}
		for _, level := range "一二三四五六七" {
			official.Prizes[string(level)+"等奖"] = model.OfficialPrize{SingleBonus: 100, WinnerCount: 1}
		}
		draw := model.DrawResult{LotteryCode: "dlt", Issue: issue, RedNumbers: official.RedNumbers, BlueNumbers: official.BlueNumbers, Official: official, VerificationStatus: verificationPartial}
		if err := db.DB.Create(&draw).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.Transaction(func(tx *gorm.DB) error { return completeStoredPrizes(tx, "dlt") }); err != nil {
		t.Fatal(err)
	}
	page, err := QueryDrawResults(DrawQueryOptions{VerificationStatus: verificationMatched})
	if err != nil || len(page.Items) != 1 || page.Items[0].Issue != "2026150" || len(page.Items[0].PrizeDetails) != 7 {
		t.Fatal("长短期号冲突未隔离", page, err)
	}
}

func TestHistoryBatchPlanRespectsUserStatusAndAliases(t *testing.T) {
	setupHistoryRepair(t)
	owner, other := uuid.New(), uuid.New()
	for _, draw := range []model.DrawResult{{LotteryCode: "ssq", Issue: "2026150"}, {LotteryCode: "dlt", Issue: "26150"}, {LotteryCode: "dlt", Issue: "2026149"}} {
		if err := db.DB.Create(&draw).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, ticket := range []model.Ticket{
		{UserID: &other, LotteryCode: "ssq", Issue: "2026150", Status: TicketStatusWon},
		{UserID: &owner, LotteryCode: "dlt", Issue: "2026150", Status: TicketStatusWon},
		{UserID: &owner, LotteryCode: "dlt", Issue: "2026150", Status: TicketStatusWon},
		{UserID: &owner, LotteryCode: "dlt", Issue: "26149", Status: TicketStatusNotWon},
	} {
		if err := db.DB.Create(&ticket).Error; err != nil {
			t.Fatal(err)
		}
	}
	batches, err := PlanVerificationBatches(DrawQueryOptions{UserID: owner.String(), PurchasedOnly: true, TicketStatus: TicketStatusWon})
	if err != nil || len(batches) != 1 || len(batches[0].IDs) != 1 {
		t.Fatal("购买范围未生效", batches, err)
	}
	draw, err := findSettlementDraw("dlt", "26150")
	if err != nil || draw.Id != batches[0].IDs[0] {
		t.Fatal("未匹配短期号", err)
	}
}

func TestResyncNumbersOnlyPreservesJisuPrizes(t *testing.T) {
	setupHistoryRepair(t)
	game := model.LotteryType{Code: "ssq", RedCount: 6, BlueCount: 1}
	item := map[string]any{"issueno": "2026150", "opendate": "2026-12-29", "number": "05 07 15 18 27 32", "blue": "03", "prize": `[{"prizename":"一等奖","singlebonus":7791586,"num":7}]`}
	for n := 0; n < 2; n++ {
		if _, _, err := saveDrawItem(game, item, saveDrawOptions{}); err != nil {
			t.Fatal(err)
		}
		delete(item, "prize")
	}
	draw, err := findSettlementDraw("ssq", "2026150")
	if err != nil || len(draw.PrizeDetails) != 1 || draw.PrizeDetails[0].SingleBonus != 7791586 {
		t.Fatal("纯号码同步丢失奖级", err)
	}
}

func TestOfficialOutcomeIndependentOfPrizeTable(t *testing.T) {
	setupHistoryRepair(t)
	owner := uuid.New()
	draw := model.DrawResult{LotteryCode: "ssq", Issue: "2026150", RedNumbers: "05,07,15,18,27,32", BlueNumbers: "03", VerificationStatus: verificationPartial}
	draw.Official = newOfficialDraw("中国福彩网", []int{5, 7, 15, 18, 27, 32}, []int{3})
	if err := db.DB.Create(&draw).Error; err != nil {
		t.Fatal(err)
	}
	buy := func(blue string) {
		ticket := model.Ticket{UserID: &owner, LotteryCode: "ssq", Issue: draw.Issue, Status: TicketStatusNotWon,
			Entries: []model.TicketEntry{{RedNumbers: "01,02,03,04,05,06", BlueNumbers: blue, Multiple: 2}}}
		if err := db.DB.Create(&ticket).Error; err != nil {
			t.Fatal(err)
		}
	}
	check := func() *OfficialTicket {
		page, err := QueryDrawResults(DrawQueryOptions{UserID: owner.String()})
		if err != nil || len(page.Items) != 1 {
			t.Fatal(err)
		}
		return page.Items[0].MyResult.Official
	}
	buy("15")
	if result := check(); result == nil || result.Different || result.IsWinning {
		t.Fatal("奖级不全时仍能确认未中奖", result)
	}
	buy("03")
	if result := check(); result == nil || result.Different || !result.IsWinning || result.Jisu == nil || !result.Jisu.IsWinning || result.PrizeAmount != nil {
		t.Fatal("已命中不能因为缺奖金而显示未中奖或零元", result)
	}
	stubOfficialPage(t, func(*http.Request) string {
		return `{"state":0,"result":[{"name":"双色球","code":"2026150","red":"05,07,15,18,27,32","blue":"03"}]}`
	})
	counts, err := VerifyDrawBatch(t.Context(), VerificationBatch{IDs: []uuid.UUID{draw.Id}, ApplyOfficial: true}, owner.String())
	if err != nil || counts.Won != 1 || counts.NotWon != 0 || counts.BonusPending != 1 || counts.Applied != 0 {
		t.Fatalf("缺少奖金时应统计已中奖但不覆盖金额 %+v %v", counts, err)
	}
	draw.Official.Prizes["六等奖"] = model.OfficialPrize{SingleBonus: 5, WinnerCount: 1}
	if err := db.DB.Save(&draw).Error; err != nil {
		t.Fatal(err)
	}
	if result := check(); result == nil || !result.IsWinning || result.PrizeAmount == nil || *result.PrizeAmount != 10 {
		t.Fatal("应按本期实际命中的奖级汇总", result)
	}
	draw.Official.RefreshFailed = true
	if err := db.DB.Save(&draw).Error; err != nil {
		t.Fatal(err)
	}
	if result := check(); result != nil {
		t.Fatal("官网刷新失败不得显示已双重确认", result)
	}
}
