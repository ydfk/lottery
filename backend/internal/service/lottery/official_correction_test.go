package lottery

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"
)

func TestOfficialCorrectionRequiresConfirmationAndIsAccountScoped(t *testing.T) {
	setupHistoryRepair(t)
	draw := legacyDraw(t, "2026152", "2026150", "2026-12-29", "03")
	owner, other := uuid.New(), uuid.New()
	create := func(user uuid.UUID) model.Ticket {
		ticket := model.Ticket{LotteryCode: "ssq", UserID: &user, Issue: draw.Issue, ManualDrawDate: &draw.DrawDate, Status: TicketStatusNotWon,
			Entries: []model.TicketEntry{{RedNumbers: draw.RedNumbers, BlueNumbers: draw.BlueNumbers, Multiple: 2}}}
		if err := db.DB.Create(&ticket).Error; err != nil {
			t.Fatal(err)
		}
		return ticket
	}
	ticket := create(owner)
	create(other)
	stubOfficialPage(t, func(r *http.Request) string {
		return `{"state":0,"result":[{"name":"双色球","code":"2026150","date":"2026-12-29(二)","red":"05,07,15,18,27,32","blue":"03","prizegrades":[{"type":1,"typenum":"1","typemoney":"5000000"}]}]}`
	})
	verified, err := VerifyDraw(t.Context(), draw.Id)
	if err != nil || verified.Official == nil || verified.Official.CorrectedIssue != "2026150" || verified.VerificationStatus != verificationMismatch {
		t.Fatalf("没有提出更正 %+v %v", verified, err)
	}
	req := SettlementRequest{Source: "official", TicketID: &ticket.Id, CheckedAt: &verified.Official.CheckedAt}
	for _, issue := range []string{"", "2026149"} {
		req.CorrectedIssue = issue
		if _, err := SetIssueSettlement(owner.String(), draw.Id, req); !errors.Is(err, ErrSettlementConflict) {
			t.Fatal("不能未经确认跨期判奖", err)
		}
	}
	req.CorrectedIssue = "2026150"
	stale := verified.Official.CheckedAt.Add(-time.Minute)
	req.CheckedAt = &stale
	if _, err := SetIssueSettlement(owner.String(), draw.Id, req); !errors.Is(err, ErrSettlementConflict) {
		t.Fatal("不应使用过时确认", err)
	}
	if original := querySingleTicketByUser(t, owner.String()); original.Issue != draw.Issue || original.PrizeAmount != 0 {
		t.Fatal("核对时提前改号或结算")
	}
	req.CheckedAt = &verified.Official.CheckedAt
	result, err := SetIssueSettlement(owner.String(), draw.Id, req)
	if err != nil || result.Ticket == nil || result.Ticket.Issue != "2026150" || result.Draw.Issue != "2026150" || result.Ticket.PrizeAmount != 10000000 || result.Draw.Official.CorrectedIssue != "" {
		t.Fatalf("确认后未重算 %+v %v", result, err)
	}
	if foreign := querySingleTicketByUser(t, other.String()); foreign.Issue != draw.Issue || foreign.PrizeAmount != 0 {
		t.Fatal("更改了其他账号票据")
	}
	if stats := loadDashboardStats("ssq", owner.String()); stats.TotalPrize != 10000000 || stats.WonTickets != 1 {
		t.Fatal("未刷新统计", stats)
	}
}

func TestOfficialBatchAppliesMismatchesAndSkipsIncomplete(t *testing.T) {
	setupHistoryRepair(t)
	owner := uuid.New()
	var ids []uuid.UUID
	for _, issue := range []string{"2026060", "2026062", "2026063"} {
		date := map[string]string{"2026060": "2026-05-28", "2026062": "2026-05-31", "2026063": "2026-06-02"}[issue]
		draw := model.DrawResult{LotteryCode: "ssq", Issue: issue, DrawDate: parseDrawDate(date), VerificationStatus: verificationMismatch, RedNumbers: "01,02,03,04,05,06", BlueNumbers: "03"}
		if err := db.DB.Create(&draw).Error; err != nil {
			t.Fatal(err)
		}
		ids = append(ids, draw.Id)
		ticket := model.Ticket{LotteryCode: "ssq", UserID: &owner, Issue: issue, ManualDrawDate: &draw.DrawDate, Status: TicketStatusNotWon,
			Entries: []model.TicketEntry{{RedNumbers: "07,09,10,16,22,27", BlueNumbers: "11"}}}
		if err := db.DB.Create(&ticket).Error; err != nil {
			t.Fatal(err)
		}
	}
	plan, err := PlanVerificationBatches(DrawQueryOptions{VerificationStatus: verificationMismatch})
	if err != nil || len(plan) != 1 || len(plan[0].IDs) != 3 {
		t.Fatal("差异记录未入批次", err, plan)
	}
	stubOfficialPage(t, func(r *http.Request) string {
		first := strings.Replace(welfareFixture, `"code":"2026060"`, `"code":"2026060","date":"2026-05-28"`, 1)
		return strings.Replace(first, `"result":[`, `"result":[{"name":"双色球","code":"2026061","date":"2026-05-31","red":"07,09,10,16,22,27","blue":"11","prizegrades":[{"type":1,"typenum":"1","typemoney":"120"}]},{"name":"双色球","code":"2026062","date":"2026-06-02","red":"07,09,10,16,22,27","blue":"11"},`, 1)
	})
	counts, err := VerifyDrawBatch(t.Context(), VerificationBatch{IDs: ids, ApplyOfficial: true}, owner.String())
	if err != nil || counts.Applied != 2 || counts.Corrected != 1 || counts.NotApplied != 1 {
		t.Fatalf("批量应用失败 %+v %v", counts, err)
	}
	if stats := loadDashboardStats("", owner.String()); stats.WonTickets != 2 || stats.TotalPrize != 5502134 {
		t.Fatal("批量统计金额错误", stats)
	}
}

func TestTicketPreviewOwnerAndNoWrites(t *testing.T) {
	setupHistoryRepair(t)
	owner := uuid.New()
	ticket := model.Ticket{UserID: &owner, Issue: "2026060", LotteryCode: "ssq", Status: TicketStatusNotWon,
		Entries: []model.TicketEntry{{RedNumbers: "07,09,10,16,22,27", BlueNumbers: "11"}}}
	if err := db.DB.Create(&ticket).Error; err != nil {
		t.Fatal(err)
	}
	official, err := parseWelfareDraw([]byte(welfareFixture), ticket.Issue)
	if err != nil {
		t.Fatal(err)
	}
	result := DrawHistoryItem{LotteryCode: "ssq", Issue: ticket.Issue, Official: official, jisu: &model.OfficialDraw{RedNumbers: "01,02,03,04,05,06", BlueNumbers: "07"}}
	if err := AttachTicketPreview(uuid.NewString(), ticket.Id, &result); err == nil || result.OfficialTicket != nil {
		t.Fatal("泄漏其他账号试算")
	}
	if err := AttachTicketPreview(owner.String(), ticket.Id, &result); err != nil || result.OfficialTicket == nil || !result.OfficialTicket.Different || *result.OfficialTicket.PrizeAmount != 5502014 {
		t.Fatal("未返回官方试算", err)
	}
	if ticket := querySingleTicketByUser(t, owner.String()); ticket.Status != TicketStatusNotWon || ticket.PrizeAmount != 0 {
		t.Fatal("试算不应结算")
	}
}
