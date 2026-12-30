package lottery

import (
	model "go-fiber-starter/internal/model/lottery"
	"gorm.io/gorm"
)

// 开奖行只展示当前账号实际购买的票据，不把未购买的推荐计为未中奖。
type DrawOutcome struct {
	Official     *OfficialTicket `json:"official,omitempty"`
	TicketCount  int             `json:"ticketCount"`
	WonCount     int             `json:"wonCount"`
	PendingCount int             `json:"pendingCount"`
	PrizeAmount  float64         `json:"prizeAmount"`
}

func attachDrawOutcomes(tx *gorm.DB, userID string, items []DrawHistoryItem) error {
	if len(items) == 0 || userID == "" {
		return nil
	}
	type drawKey struct{ code, issue string }
	byIssue := map[drawKey][]*DrawHistoryItem{}
	issues := make([]string, 0, len(items)*2)
	for i := range items {
		item := &items[i]
		key := drawKey{item.LotteryCode, normalizeIssueByCode(item.LotteryCode, item.Issue)}
		if byIssue[key] == nil {
			issues = append(issues, issueAliases(item.LotteryCode, item.Issue)...)
		}
		byIssue[key] = append(byIssue[key], item)
		item.MyResult = &DrawOutcome{}
	}
	var tickets []model.Ticket
	if err := tx.Select("id", "lottery_code", "issue", "status", "prize_amount", "manual_draw_date").Preload("Entries").
		Where("user_id = ? AND issue IN ?", userID, issues).Find(&tickets).Error; err != nil {
		return err
	}
	for _, ticket := range tickets {
		for _, item := range byIssue[drawKey{ticket.LotteryCode, normalizeIssueByCode(ticket.LotteryCode, ticket.Issue)}] {
			item.MyResult.addTicket(ticket, item)
		}
	}
	return nil
}

func (result *DrawOutcome) addTicket(ticket model.Ticket, item *DrawHistoryItem) {
	result.TicketCount++
	switch ticket.Status {
	case TicketStatusWon:
		result.WonCount++
		result.PrizeAmount += ticket.PrizeAmount
	case TicketStatusNotWon:
	default:
		result.PendingCount++
	}
	// 任一张票无法复算时，不把其余票据的结果当成整期结论。
	if item.Official == nil || item.Official.RefreshFailed || item.Official.CorrectedIssue != "" ||
		(ticket.ManualDrawDate != nil && !ticket.ManualDrawDate.IsZero() && !normalizeDateOnly(*ticket.ManualDrawDate).Equal(normalizeDateOnly(item.DrawDate))) {
		result.Official = nil
		return
	}
	trial := compareTicket(ticket, item.Official, item.jisu)
	if result.TicketCount == 1 || trial == nil {
		result.Official = trial
		return
	}
	if result.Official == nil {
		return
	}
	total := result.Official
	total.IsWinning = total.IsWinning || trial.IsWinning
	total.Different = total.Different || trial.Different
	total.WinningDifferent = total.WinningDifferent || trial.WinningDifferent
	total.AmountDifferent = total.AmountDifferent || trial.AmountDifferent
	if total.Jisu != nil && trial.Jisu != nil {
		total.Jisu.IsWinning = total.Jisu.IsWinning || trial.Jisu.IsWinning
		if total.Jisu.PrizeAmount == nil || trial.Jisu.PrizeAmount == nil {
			total.Jisu.PrizeAmount = nil
		} else {
			*total.Jisu.PrizeAmount += *trial.Jisu.PrizeAmount
		}
	} else {
		total.Jisu = nil
	}
	total.PrizeNames = append(total.PrizeNames, trial.PrizeNames...)
	if total.PrizeAmount == nil || trial.PrizeAmount == nil {
		total.PrizeAmount = nil
	} else {
		*total.PrizeAmount += *trial.PrizeAmount
	}
}

func attachSingleOutcome(tx *gorm.DB, userID string, item *DrawHistoryItem) error {
	items := []DrawHistoryItem{*item}
	if err := attachDrawOutcomes(tx, userID, items); err != nil {
		return err
	}
	item.MyResult = items[0].MyResult
	return nil
}
