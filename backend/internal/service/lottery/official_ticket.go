package lottery

import (
	"fmt"
	"math"

	model "go-fiber-starter/internal/model/lottery"
)

type OfficialTicket struct {
	IsWinning   bool     `json:"isWinning"`
	PrizeAmount *float64 `json:"prizeAmount,omitempty"`
	Different   bool     `json:"different"`
	PrizeNames  []string `json:"prizeNames"`
}

// 仅在读取当前用户的票据时复算，不改写中奖记录、统计和原始接口数据。
func compareTicket(ticket model.Ticket, official *model.OfficialDraw) *OfficialTicket {
	if official == nil || len(ticket.Entries) == 0 || ticket.Status == TicketStatusPending {
		return nil
	}
	issue := normalizeIssueByCode(ticket.LotteryCode, ticket.Issue)
	if ticket.LotteryCode == "dlt" && issue < "2019019" {
		return nil
	}
	result := &OfficialTicket{PrizeNames: []string{}}
	total := 0.0
	complete := true
	for _, entry := range ticket.Entries {
		prize, known := judgeOfficial(ticket.LotteryCode, issue, entry.RedNumbers, entry.BlueNumbers, entry.IsAdditional, official)
		if prize.IsWinning != entry.IsWinning || (prize.IsWinning && prize.PrizeName != entry.PrizeName) {
			result.Different = true
		}
		if !prize.IsWinning {
			continue
		}
		result.IsWinning = true
		result.PrizeNames = append(result.PrizeNames, prize.PrizeName)
		amount := prize.PrizeAmount * float64(max(1, entry.Multiple))
		complete = complete && known
		if known && math.Abs(amount-entry.PrizeAmount) >= 0.005 {
			result.Different = true
		}
		total += amount
	}
	if complete {
		result.PrizeAmount = &total
		if math.Abs(total-ticket.PrizeAmount) >= 0.005 {
			result.Different = true
		}
	}
	if (ticket.Status == TicketStatusWon) != result.IsWinning {
		result.Different = true
	}
	return result
}

// 预览和实际结算共用同一套奖级规则。第二个返回值表示命中奖金是否已公布。
func judgeOfficial(code, issue, reds, blues string, additional bool, official *model.OfficialDraw) (PrizeResult, bool) {
	red := countHit(parseCSVNumbers(reds), parseCSVNumbers(official.RedNumbers))
	blue := countHit(parseCSVNumbers(blues), parseCSVNumbers(official.BlueNumbers))
	name := resolveSSQPrizeName(red, blue == 1)
	summary := fmt.Sprintf("%d红%d蓝", red, blue)
	if code == "dlt" {
		summary = fmt.Sprintf("%d前%d后", red, blue)
		name = resolveDLTPrizeName(red, blue)
		if normalizeIssueByCode(code, issue) < "2026014" {
			name = legacySportsPrize(red, blue)
		}
	} else if _, ok := official.Prizes["福运奖"]; ok && red == 3 && blue == 0 {
		name = "福运奖"
	}
	prize := PrizeResult{IsWinning: name != "", PrizeName: name, MatchSummary: summary}
	if !prize.IsWinning {
		return prize, true
	}
	prize.PrizeAmount = official.Prizes[name].SingleBonus
	known := prize.PrizeAmount > 0
	if code == "dlt" && additional && (name == "一等奖" || name == "二等奖") {
		extra := official.Prizes[name+"(追加)"].SingleBonus
		known = known && extra > 0
		prize.PrizeAmount += extra
	}
	return prize, known
}

// 大乐透 19019 至 26013 期采用九个奖级。
func legacySportsPrize(red, blue int) string {
	return map[[2]int]string{
		{5, 2}: "一等奖", {5, 1}: "二等奖", {5, 0}: "三等奖", {4, 2}: "四等奖",
		{4, 1}: "五等奖", {3, 2}: "六等奖", {4, 0}: "七等奖", {3, 1}: "八等奖", {2, 2}: "八等奖",
		{3, 0}: "九等奖", {2, 1}: "九等奖", {1, 2}: "九等奖", {0, 2}: "九等奖",
	}[[2]int{red, blue}]
}
