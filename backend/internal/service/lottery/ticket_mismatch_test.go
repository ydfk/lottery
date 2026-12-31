package lottery

import (
	"testing"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"

	"github.com/google/uuid"
)

func TestHistoryMismatchFilterAndBatch(t *testing.T) {
	setupHistoryRepair(t)
	owner, other := uuid.New(), uuid.New()
	create := func(issue string, official *model.OfficialDraw, status string) model.DrawResult {
		t.Helper()
		draw := model.DrawResult{LotteryCode: "ssq", Issue: issue, Source: "jisuapi", RedNumbers: "01,02,03,04,05,06",
			BlueNumbers: "07", VerificationStatus: status, Official: official,
			PrizeDetails: []model.DrawPrize{{PrizeName: "六等奖", SingleBonus: 5}}}
		if err := db.DB.Create(&draw).Error; err != nil {
			t.Fatal(err)
		}
		return draw
	}
	buy := func(user uuid.UUID, draw model.DrawResult, blue, status string, cost float64) {
		t.Helper()
		ticket := model.Ticket{UserID: &user, LotteryCode: draw.LotteryCode, Issue: draw.Issue, Status: status,
			CostAmount: cost, Entries: []model.TicketEntry{{RedNumbers: "11,12,13,14,15,16", BlueNumbers: blue}}}
		if err := db.DB.Create(&ticket).Error; err != nil {
			t.Fatal(err)
		}
	}
	official := &model.OfficialDraw{RedNumbers: "01,02,03,04,05,06", BlueNumbers: "07", PrizeOnlyDifference: true,
		Prizes: map[string]model.OfficialPrize{"六等奖": {SingleBonus: 8}}}
	amount := create("2026060", official, verificationMismatch)
	buy(owner, amount, "07", TicketStatusWon, 6)
	buy(owner, amount, "10", TicketStatusNotWon, 10)
	buy(other, amount, "07", TicketStatusWon, 20)
	buy(owner, create("2026061", nil, ""), "10", TicketStatusNotWon, 12)
	buy(owner, create("2026062", &model.OfficialDraw{RefreshFailed: true}, verificationUnavailable), "10", TicketStatusNotWon, 14)
	issue := create("2026063", &model.OfficialDraw{CorrectedIssue: "2026062"}, verificationMismatch)
	buy(owner, issue, "10", TicketStatusNotWon, 2)
	buy(owner, issue, "11", TicketStatusNotWon, 4)
	buy(owner, create("2026064", &model.OfficialDraw{RedNumbers: official.RedNumbers, BlueNumbers: "08"}, verificationMismatch), "08", TicketStatusNotWon, 8)
	buy(owner, create("2026065", official, verificationMismatch), "10", TicketStatusNotWon, 18)
	buy(other, create("2026066", official, verificationMismatch), "07", TicketStatusWon, 30)

	query := TicketQueryOptions{UserID: owner.String(), MismatchOnly: true, Sort: "cost_high", PageSize: 2}
	for i, want := range [][]float64{{8, 6}, {4, 2}} {
		query.Page = i + 1
		got, err := QueryAllTickets(query)
		if err != nil || got.Total != 4 || got.HasMore != (i == 0) || len(got.Items) != 2 || got.Items[0].CostAmount != want[0] || got.Items[1].CostAmount != want[1] {
			t.Fatalf("差异记录应先按账号和票据筛选再分页，第 %d 页错误 %v / %+v", i+1, err, got)
		}
	}
	query.Page, query.Status, query.LotteryCode = 1, TicketStatusWon, "ssq"
	if got, err := QueryAllTickets(query); err != nil || got.Total != 1 || got.Items[0].Issue != amount.Issue {
		t.Fatal("中奖状态与差异筛选应同时生效", err)
	}
	plan, err := PlanVerificationBatches(DrawQueryOptions{UserID: owner.String(), PurchasedOnly: true, MismatchOnly: true, TicketStatus: TicketStatusNotWon})
	if err != nil || len(plan) != 1 || len(plan[0].IDs) != 2 || plan[0].IDs[0] != issue.Id {
		t.Fatalf("批量核对范围错误 %+v %v", plan, err)
	}
	query.LotteryCode = "dlt"
	if got, err := QueryAllTickets(query); err != nil || got.Total != 0 || len(got.Items) != 0 {
		t.Fatal("空结果不应回退到全部历史", err)
	}
}
