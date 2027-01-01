package lottery

import (
	"context"
	"errors"
	"fmt"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"

	"gorm.io/gorm"
)

// 票面日期优先。未保存日期的推荐购买只允许使用同账号、同彩种、同期推荐的日期。
func ticketDrawDay(ticket model.Ticket) (*time.Time, error) {
	if ticket.ManualDrawDate != nil && !ticket.ManualDrawDate.IsZero() {
		return ticket.ManualDrawDate, nil
	}
	if ticket.RecommendationID == nil || ticket.UserID == nil {
		return nil, nil
	}
	var rec model.Recommendation
	err := db.DB.Select("draw_date").Where("id = ? AND user_id = ? AND lottery_code = ? AND issue IN ?",
		*ticket.RecommendationID, *ticket.UserID, ticket.LotteryCode, issueAliases(ticket.LotteryCode, ticket.Issue)).
		Limit(1).Find(&rec).Error
	return rec.DrawDate, err
}

// 只对能复现旧版固定星期算法的错期改用休市日历查询，实际改号仍由入库后的历史修复校验。
func legacyTicketTarget(def Definition, issue string, day *time.Time) (string, error) {
	if day == nil || day.IsZero() || def.DrawSchedule.AnchorIssue == "" || (def.Code != "ssq" && def.Code != "dlt") {
		return issue, nil
	}
	schedule, err := parseDrawSchedule(def)
	if err != nil {
		return "", err
	}
	anchor, ok, err := parseConfiguredAnchor(def, schedule)
	if err != nil || !ok {
		return issue, err
	}
	date := normalizeDateOnly(*day)
	if date.Year() != anchor.drawAt.Year() || !schedule.matches(date) {
		return issue, nil
	}
	legacy, err := legacyIssueOnDate(anchor, schedule, date)
	if err != nil || legacy != issue {
		return issue, err
	}
	return resolveIssueByDrawAt(anchor, schedule.atDate(date), schedule)
}

func syncMissingTicketDraw(ctx context.Context, ticket model.Ticket, now time.Time) error {
	day, err := ticketDrawDay(ticket)
	if err != nil {
		return err
	}
	if shouldDeferSettlementAt(ticket.LotteryCode, day, now) {
		return resetTicketPending(ticket.Id.String())
	}
	def, err := GetDefinition(ticket.LotteryCode)
	if err != nil {
		return err
	}
	issue, err := legacyTicketTarget(def, ticket.Issue, day)
	if err != nil {
		return err
	}
	var requiredDay time.Time
	if issue != ticket.Issue {
		requiredDay = normalizeDateOnly(*day)
		draw, lookupErr := findSettlementDraw(def.Code, issue)
		if lookupErr == nil {
			if !normalizeDateOnly(draw.DrawDate).Equal(requiredDay) || historicalIssue(def, *draw) != issue {
				return fmt.Errorf("本地第 %s 期开奖与票据日期或原始记录不符，未更改票据", issue)
			}
			if err := settleSyncedIssue(def, issue, true); err != nil {
				return err
			}
			return confirmTicketIssue(ticket, issue)
		}
		if !errors.Is(lookupErr, gorm.ErrRecordNotFound) {
			return lookupErr
		}
	}
	result, err := syncDrawIssueForDay(ctx, def.Code, issue, requiredDay)
	if err != nil {
		return err
	}
	if result.SyncedCount == 0 {
		return fmt.Errorf("极速数据暂未返回第 %s 期有效开奖号码，请稍后重试", issue)
	}
	if issue != ticket.Issue {
		return confirmTicketIssue(ticket, issue)
	}
	return nil
}

func confirmTicketIssue(ticket model.Ticket, issue string) error {
	var latest model.Ticket
	if err := db.DB.Select("issue").First(&latest, "id = ?", ticket.Id).Error; err != nil {
		return err
	}
	if normalizeIssueByCode(ticket.LotteryCode, latest.Issue) != issue {
		return fmt.Errorf("第 %s 期票据未能安全匹配第 %s 期开奖，请核实票面期号", ticket.Issue, issue)
	}
	return nil
}
