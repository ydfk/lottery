package lottery

import (
	"errors"

	model "go-fiber-starter/internal/model/lottery"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// 票面有独立期号，不能跟着错误的开奖行整体改号。仅迁移开奖日吻合或由同账号推荐明确关联的票。
func moveDatedPurchases(tx *gorm.DB, move historyCorrection) error {
	code := move.draw.LotteryCode
	day := normalizeDateOnly(move.draw.DrawDate)
	aliases := issueAliases(code, move.from)
	var recommendations []model.Recommendation
	if err := tx.Where("lottery_code = ? AND issue IN ?", code, aliases).Find(&recommendations).Error; err != nil {
		return err
	}
	moved := map[uuid.UUID]uuid.UUID{}
	for _, rec := range recommendations {
		if rec.DrawDate == nil || !normalizeDateOnly(*rec.DrawDate).Equal(day) {
			continue
		}
		if err := tx.Model(&rec).Updates(map[string]any{"issue": move.to, "draw_date": move.draw.DrawDate}).Error; err != nil {
			return err
		}
		if rec.UserID != nil {
			moved[rec.Id] = *rec.UserID
		}
	}
	var tickets []model.Ticket
	if err := tx.Where("lottery_code = ? AND issue IN ?", code, aliases).Find(&tickets).Error; err != nil {
		return err
	}
	for _, ticket := range tickets {
		if ticket.ManualDrawDate != nil && !ticket.ManualDrawDate.IsZero() {
			if !normalizeDateOnly(*ticket.ManualDrawDate).Equal(day) {
				continue
			}
		} else {
			if ticket.RecommendationID == nil || ticket.UserID == nil {
				continue
			}
			if owner, ok := moved[*ticket.RecommendationID]; !ok || owner != *ticket.UserID {
				continue
			}
		}
		if err := tx.Model(&ticket).Update("issue", move.to).Error; err != nil {
			return err
		}
	}
	return nil
}

// 账户确认过的官方结果始终按原始票面期号读取，不能随旧接口记录一起改号。
// 统计和趋势直接聚合票据金额，和每注明细一起在提交时生效。
func recalculateHistory(tx *gorm.DB, code, issue string) error {
	scope := func(q *gorm.DB) *gorm.DB {
		return q.Where("lottery_code = ? AND issue IN ?", code, issueAliases(code, issue))
	}
	var draws []model.DrawResult
	if err := tx.Scopes(scope).Preload("PrizeDetails").Find(&draws).Error; err != nil {
		return err
	}
	if len(draws) == 0 {
		if err := resetTicketsPendingByIssueWithDB(tx, code, issue); err != nil {
			return err
		}
		return resetRecommendationsPendingByIssueWithDB(tx, code, issue)
	}
	if len(draws) != 1 || issueConflict(draws[0]) != "" {
		return errHistoryConflict
	}
	draw := draws[0]
	var tickets []model.Ticket
	if err := tx.Scopes(scope).Preload("Entries").Find(&tickets).Error; err != nil {
		return err
	}
	for _, ticket := range tickets {
		selected, err := selectedOfficial(tx, ticket.UserID, code, issue)
		if err != nil {
			return err
		}
		err = settleTicket(tx, ticket, newSettlementJudge(draw, selected))
		if errors.Is(err, errMissingBonus) {
			err = resetTicketPendingWithDB(tx, ticket.Id.String())
		}
		if err != nil {
			return err
		}
	}
	var recommendations []model.Recommendation
	if err := tx.Scopes(scope).Preload("Entries").Find(&recommendations).Error; err != nil {
		return err
	}
	for _, rec := range recommendations {
		selected, err := selectedOfficial(tx, rec.UserID, code, issue)
		if err != nil {
			return err
		}
		err = settleRecommendation(tx, rec, newSettlementJudge(draw, selected))
		if errors.Is(err, errMissingBonus) {
			err = resetRecommendationPending(tx, rec)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
