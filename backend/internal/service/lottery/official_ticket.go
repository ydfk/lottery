package lottery

import (
	"fmt"
	"math"

	model "go-fiber-starter/internal/model/lottery"
)

type JisuTicket struct {
	IsWinning   bool     `json:"isWinning"`
	PrizeAmount *float64 `json:"prizeAmount,omitempty"`
}

type OfficialTicket struct {
	IsWinning        bool        `json:"isWinning"`
	PrizeAmount      *float64    `json:"prizeAmount,omitempty"`
	Different        bool        `json:"different"`
	WinningDifferent bool        `json:"winningDifferent,omitempty"`
	AmountDifferent  bool        `json:"amountDifferent,omitempty"`
	PrizeNames       []string    `json:"prizeNames"`
	Jisu             *JisuTicket `json:"jisu,omitempty"`
}

// 两份公告使用相同期次的规则判奖。极速快照只读取原始号码、奖级，不能混入官方补全值或用户选定的结算结果。
func jisuSnapshot(draw model.DrawResult) *model.OfficialDraw {
	if draw.Source == "official" || draw.RedNumbers == "" || draw.BlueNumbers == "" {
		return nil
	}
	snapshot := &model.OfficialDraw{RedNumbers: draw.RedNumbers, BlueNumbers: draw.BlueNumbers, Prizes: make(map[string]model.OfficialPrize)}
	for _, prize := range draw.PrizeDetails {
		snapshot.Prizes[officialPrizeName(prize.PrizeName)] = model.OfficialPrize{SingleBonus: prize.SingleBonus, WinnerCount: prize.WinnerCount}
	}
	return snapshot
}

func compareTicket(ticket model.Ticket, official, jisu *model.OfficialDraw) *OfficialTicket {
	if official == nil || official.RefreshFailed || official.CorrectedIssue != "" || len(ticket.Entries) == 0 || ticket.Status == TicketStatusPending {
		return nil
	}
	issue := normalizeIssueByCode(ticket.LotteryCode, ticket.Issue)
	if ticket.LotteryCode == "dlt" && issue < "2019019" {
		return nil
	}
	result := &OfficialTicket{PrizeNames: []string{}, PrizeAmount: new(float64)}
	if jisu != nil {
		result.Jisu = &JisuTicket{PrizeAmount: new(float64)}
	}
	for _, entry := range ticket.Entries {
		multiple := float64(max(1, entry.Multiple))
		prize, known := judgeOfficial(ticket.LotteryCode, issue, entry.RedNumbers, entry.BlueNumbers, entry.IsAdditional, official)
		if prize.IsWinning {
			result.IsWinning = true
			result.PrizeNames = append(result.PrizeNames, prize.PrizeName)
		}
		addPrizeAmount(&result.PrizeAmount, prize.PrizeAmount*multiple, known)
		if jisu == nil {
			continue
		}
		raw, rawKnown := judgeOfficial(ticket.LotteryCode, issue, entry.RedNumbers, entry.BlueNumbers, entry.IsAdditional, jisu)
		result.Jisu.IsWinning = result.Jisu.IsWinning || raw.IsWinning
		addPrizeAmount(&result.Jisu.PrizeAmount, raw.PrizeAmount*multiple, rawKnown)
		// 逐注比较，避免同一期不同注的差额相互抵消。单方缺失奖金时不能认定为零元或金额冲突。
		if raw.IsWinning != prize.IsWinning {
			result.WinningDifferent = true
		} else if known && rawKnown && math.Abs(raw.PrizeAmount-prize.PrizeAmount)*multiple >= 0.005 {
			result.AmountDifferent = true
		}
		result.Different = result.Different || result.WinningDifferent || result.AmountDifferent || raw.PrizeName != prize.PrizeName
	}
	return result
}

func addPrizeAmount(total **float64, amount float64, known bool) {
	if !known {
		*total = nil
	} else if *total != nil {
		**total += amount
	}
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
