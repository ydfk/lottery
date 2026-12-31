package lottery

import (
	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"

	"github.com/google/uuid"
)

type historyMismatches struct {
	ticketIDs []uuid.UUID
	drawIDs   []uuid.UUID
}

// 只比对原始数据。采用官方结算后仍保留差异，未命中的奖级金额或注数差异不影响本票。
func ticketMismatch(ticket model.Ticket, draw model.DrawResult) bool {
	official := draw.Official
	if official != nil && official.RefreshFailed {
		return false
	}
	if draw.VerificationStatus == verificationMismatch && (official == nil || !official.PrizeOnlyDifference) {
		return true
	}
	if official == nil {
		return false
	}
	if official.CorrectedIssue != "" {
		return true
	}
	trial := compareTicket(ticket, official, jisuSnapshot(draw))
	return trial != nil && trial.Different
}

// 历史分页和批量核对共用同一范围。分批读取票据及开奖，避免为每张历史票单独查询。
func findHistoryMismatches(options TicketQueryOptions) (historyMismatches, error) {
	var result historyMismatches
	owner, err := parseRequiredUserID(options.UserID)
	if err != nil {
		return result, err
	}
	type drawKey struct{ code, issue string }
	seen := make(map[uuid.UUID]bool)
	const size = 250
	for offset := 0; ; offset += size {
		var tickets []model.Ticket
		if err := db.DB.Select("id", "lottery_code", "issue", "status").Preload("Entries").
			Where("user_id = ?", owner).Scopes(applyTicketFilters(options)).
			Order("id").Limit(size).Offset(offset).Find(&tickets).Error; err != nil {
			return result, err
		}
		if len(tickets) == 0 {
			break
		}
		issues := make([]string, 0, len(tickets)*2)
		for _, ticket := range tickets {
			issues = append(issues, issueAliases(ticket.LotteryCode, ticket.Issue)...)
		}
		var draws []model.DrawResult
		if err := db.DB.Select("id", "lottery_code", "source", "issue", "red_numbers", "blue_numbers", "verification_status", "official").
			Preload("PrizeDetails").Where("issue IN ?", issues).
			Order("created_at desc").Order("issue desc").Find(&draws).Error; err != nil {
			return result, err
		}
		// 与票据详情一样，长短期号并存时使用最新的开奖记录。
		byIssue := make(map[drawKey]model.DrawResult, len(draws))
		for _, draw := range draws {
			key := drawKey{draw.LotteryCode, normalizeIssueByCode(draw.LotteryCode, draw.Issue)}
			if _, ok := byIssue[key]; !ok {
				byIssue[key] = draw
			}
		}
		for _, ticket := range tickets {
			draw, ok := byIssue[drawKey{ticket.LotteryCode, normalizeIssueByCode(ticket.LotteryCode, ticket.Issue)}]
			if !ok || !ticketMismatch(ticket, draw) {
				continue
			}
			result.ticketIDs = append(result.ticketIDs, ticket.Id)
			if !seen[draw.Id] {
				seen[draw.Id] = true
				result.drawIDs = append(result.drawIDs, draw.Id)
			}
		}
		if len(tickets) < size {
			break
		}
	}
	return result, nil
}
