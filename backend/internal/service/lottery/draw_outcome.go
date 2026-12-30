package lottery

import (
	model "go-fiber-starter/internal/model/lottery"
	"gorm.io/gorm"
)

// 开奖行只展示当前账号实际购买的票据，不把未购买的推荐计为未中奖。
type DrawOutcome struct {
	TicketCount  int     `json:"ticketCount"`
	WonCount     int     `json:"wonCount"`
	PendingCount int     `json:"pendingCount"`
	PrizeAmount  float64 `json:"prizeAmount"`
}

func attachDrawOutcomes(tx *gorm.DB, userID string, items []DrawHistoryItem) error {
	if len(items) == 0 || userID == "" {
		return nil
	}
	type drawKey struct{ code, issue string }
	outcomes := map[drawKey]*DrawOutcome{}
	issues := make([]string, 0, len(items)*2)
	for i := range items {
		item := &items[i]
		key := drawKey{item.LotteryCode, normalizeIssueByCode(item.LotteryCode, item.Issue)}
		if outcomes[key] == nil {
			outcomes[key] = &DrawOutcome{}
			issues = append(issues, issueAliases(item.LotteryCode, item.Issue)...)
		}
		item.MyResult = outcomes[key]
	}
	var tickets []model.Ticket
	if err := tx.Select("lottery_code", "issue", "status", "prize_amount").Where("user_id = ? AND issue IN ?", userID, issues).Find(&tickets).Error; err != nil {
		return err
	}
	for _, ticket := range tickets {
		result := outcomes[drawKey{ticket.LotteryCode, normalizeIssueByCode(ticket.LotteryCode, ticket.Issue)}]
		if result == nil {
			continue
		}
		result.TicketCount++
		switch ticket.Status {
		case TicketStatusWon:
			result.WonCount++
			result.PrizeAmount += ticket.PrizeAmount
		case TicketStatusNotWon:
		default:
			result.PendingCount++
		}
	}
	return nil
}

func attachSingleOutcome(tx *gorm.DB, userID string, item *DrawHistoryItem) error {
	items := []DrawHistoryItem{*item}
	if err := attachDrawOutcomes(tx, userID, items); err != nil {
		return err
	}
	item.MyResult = items[0].MyResult
	return nil
}
