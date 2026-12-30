package lottery

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	model "go-fiber-starter/internal/model/lottery"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 只接受服务端刚核对过的同日公告。期号和时间一起校验，防止把另一张票或旧公告套进本期。
func applyIssueProposal(tx *gorm.DB, owner uuid.UUID, draw model.DrawResult, request SettlementRequest) (model.DrawResult, error) {
	candidate := draw.Official
	to := request.CorrectedIssue
	if candidate == nil || candidate.RefreshFailed || !validOfficialIssue(to) || candidate.CorrectedIssue != to ||
		draw.DrawDate.IsZero() || draw.DrawDate.In(time.Local).Format(time.DateOnly) != candidate.CorrectionDate ||
		request.CheckedAt == nil || !request.CheckedAt.Equal(candidate.CheckedAt) || len(candidate.Prizes) == 0 {
		return draw, fmt.Errorf("%w，期号或公告已变更，请重新核对", ErrSettlementConflict)
	}
	code := draw.LotteryCode
	from := normalizeIssueByCode(code, draw.Issue)
	if request.TicketID != nil {
		var ticket model.Ticket
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND user_id = ? AND lottery_code = ? AND issue IN ?", *request.TicketID, owner, code, issueAliases(code, from)).First(&ticket).Error
		if err != nil {
			return draw, err
		}
		if ticket.ManualDrawDate != nil && !ticket.ManualDrawDate.IsZero() && !normalizeDateOnly(*ticket.ManualDrawDate).Equal(normalizeDateOnly(draw.DrawDate)) {
			return draw, fmt.Errorf("%w，票面日期与官方公告不同，请核实票面", ErrSettlementConflict)
		}
	}
	var targets []model.DrawResult
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("PrizeDetails").Where("lottery_code = ? AND issue IN ?", code, issueAliases(code, to)).Find(&targets).Error; err != nil {
		return draw, err
	}
	if len(targets) > 1 || len(targets) == 1 && (!normalizeDateOnly(targets[0].DrawDate).Equal(normalizeDateOnly(draw.DrawDate)) ||
		(targets[0].Official != nil && targets[0].Official.CheckedAt.After(candidate.CheckedAt))) {
		return draw, fmt.Errorf("%w，目标期号已有不同日期或更新的公告，请核实后重新核对", ErrSettlementConflict)
	}
	if err := moveDatedPurchases(tx, historyCorrection{draw, from, to}, &owner, request.TicketID); err != nil {
		if isUniqueConstraintError(err) {
			return draw, fmt.Errorf("%w，目标期号已存在相同票据，已保留原记录", ErrSettlementConflict)
		}
		return draw, err
	}
	// 其他账号和日期不符的票据仍需原记录。仅在没有引用、无相反原始期号时原位更正。
	keepOriginal := providerIssue(draw) != "" && providerIssue(draw) != to
	for _, table := range []any{&model.Ticket{}, &model.Recommendation{}, &model.IssueSettlement{}} {
		var count int64
		if err := tx.Model(table).Where("lottery_code = ? AND issue IN ?", code, issueAliases(code, from)).Count(&count).Error; err != nil {
			return draw, err
		}
		keepOriginal = keepOriginal || count > 0
	}
	target := draw
	if len(targets) == 1 {
		target = targets[0]
	} else if keepOriginal {
		// 仅新增缺失的官方期次，不覆盖其他账号仍引用的接口行。
		target = model.DrawResult{LotteryCode: code, Issue: to, DrawDate: draw.DrawDate, Source: "official", RedNumbers: candidate.RedNumbers, BlueNumbers: candidate.BlueNumbers}
		for name, level := range candidate.Prizes {
			target.PrizeDetails = append(target.PrizeDetails, model.DrawPrize{PrizeName: name, SingleBonus: level.SingleBonus, WinnerCount: level.WinnerCount})
		}
		if err := tx.Create(&target).Error; err != nil {
			return draw, err
		}
	}
	snapshot := *candidate
	snapshot.CorrectedIssue, snapshot.CorrectionDate = "", ""
	target.Issue = to
	target.Official = &snapshot
	target.VerificationStatus = compareAndComplete(target, &snapshot)
	target.VerificationMessage = ""
	target.VerificationAttempt = draw.VerificationAttempt
	err := tx.Model(&target).Select("Issue", "Official", "VerificationStatus", "VerificationMessage", "VerificationAttempt").Updates(&target).Error
	return target, err
}
