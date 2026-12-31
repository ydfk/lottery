package lottery

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"
)

func TestBatchRetainsSourceComparisonAfterSettlement(t *testing.T) {
	for _, tc := range []struct {
		name, blue                      string
		bonus                           float64
		winningConflict, amountConflict int
	}{
		{"极速未中官方中", "04", 5, 1, 0},
		{"双方中奖金额不同", "03", 8, 0, 1},
		{"双方中奖金额一致", "03", 5, 0, 0},
		{"极速未返回奖金", "03", 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupHistoryRepair(t)
			owner := uuid.New()
			draw := model.DrawResult{LotteryCode: "ssq", Issue: "2026150", Source: "jisuapi", RedNumbers: "05,07,15,18,27,32", BlueNumbers: tc.blue}
			if tc.bonus > 0 {
				draw.PrizeDetails = []model.DrawPrize{{PrizeName: "六等奖", WinnerCount: 9835933, SingleBonus: tc.bonus}}
			}
			if err := db.DB.Create(&draw).Error; err != nil {
				t.Fatal(err)
			}
			ticket := model.Ticket{LotteryCode: "ssq", Issue: draw.Issue, UserID: &owner, Status: TicketStatusNotWon,
				Entries: []model.TicketEntry{{RedNumbers: "01,02,03,04,05,06", BlueNumbers: "03", Multiple: 2}}}
			if err := db.DB.Create(&ticket).Error; err != nil {
				t.Fatal(err)
			}
			stubOfficialPage(t, func(*http.Request) string { return ssq150Notice })
			for range 2 {
				counts, err := VerifyDrawBatch(t.Context(), VerificationBatch{IDs: []uuid.UUID{draw.Id}, ApplyOfficial: true}, owner.String())
				if err != nil || counts.Applied != 1 || counts.WinningConflicts != tc.winningConflict || counts.AmountConflicts != tc.amountConflict || len(counts.Conflicts) != tc.winningConflict+tc.amountConflict {
					t.Fatal(counts, err)
				}
				detail, err := GetTicketDetail(ticket.Id.String(), owner.String())
				if err != nil || detail.Settlement == nil || detail.PrizeAmount != 10 {
					t.Fatal("官方金额未入账", err)
				}
				history, err := QueryAllTickets(TicketQueryOptions{UserID: owner.String(), MismatchOnly: true})
				if err != nil || history.Total != int64(tc.winningConflict+tc.amountConflict) {
					t.Fatal("应用官方后，筛选应继续依据两边原始结果，未知奖金不算金额差异", err)
				}
				page, err := QueryDrawResults(DrawQueryOptions{UserID: owner.String()})
				if err != nil || len(page.Items) != 1 {
					t.Fatal(err)
				}
				for _, trial := range []*OfficialTicket{detail.OfficialTicket, page.Items[0].MyResult.Official} {
					if trial == nil || trial.Jisu == nil || trial.Jisu.IsWinning != (tc.blue == "03") || !trial.IsWinning || trial.PrizeAmount == nil || *trial.PrizeAmount != 10 || trial.Different != (tc.winningConflict+tc.amountConflict > 0) {
						t.Fatalf("原始判奖结果丢失 %+v", trial)
					}
					if tc.bonus == 0 && trial.Jisu.PrizeAmount != nil {
						t.Fatal("官方补全金额不能当作极速原始金额")
					}
					if tc.blue == "03" && tc.bonus > 0 && (trial.Jisu.PrizeAmount == nil || *trial.Jisu.PrizeAmount != tc.bonus*2) {
						t.Fatal("极速金额被覆盖")
					}
				}
			}
		})
	}
}

func TestSourceComparisonDoesNotHideReversedOrOffsetWins(t *testing.T) {
	jisu := newOfficialDraw("极速数据", []int{5, 7, 15, 18, 27, 32}, []int{4})
	official := newOfficialDraw("中国福彩网", []int{5, 7, 15, 18, 27, 32}, []int{3})
	jisu.Prizes["六等奖"] = model.OfficialPrize{SingleBonus: 5}
	official.Prizes["六等奖"] = model.OfficialPrize{SingleBonus: 5}
	ticket := model.Ticket{LotteryCode: "ssq", Issue: "2026150", Status: TicketStatusNotWon,
		Entries: []model.TicketEntry{{RedNumbers: "01,02,03,04,05,06", BlueNumbers: "04"}}}
	trial := compareTicket(ticket, official, jisu)
	if !trial.WinningDifferent || !trial.Jisu.IsWinning || trial.IsWinning {
		t.Fatal("极速中奖、官方未中奖的差异丢失")
	}
	ticket.Entries = append(ticket.Entries, model.TicketEntry{RedNumbers: "01,02,03,04,05,06", BlueNumbers: "03"})
	trial = compareTicket(ticket, official, jisu)
	if !trial.WinningDifferent || !trial.IsWinning || !trial.Jisu.IsWinning || *trial.PrizeAmount != *trial.Jisu.PrizeAmount {
		t.Fatal("两方奖金总额相同也应标出命中注不同")
	}
	ticket.Entries = ticket.Entries[:1]
	ticket.Entries[0].BlueNumbers = "16"
	trial = compareTicket(ticket, official, jisu)
	if trial.Different || trial.IsWinning || trial.Jisu.IsWinning {
		t.Fatal("开奖不同但两边均未中奖，应明确判奖一致")
	}
	trial = compareTicket(ticket, official, nil)
	if trial.Jisu != nil || trial.Different {
		t.Fatal("缺少极速记录时不得伪造对照")
	}
}
