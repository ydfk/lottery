package lottery

import (
	"context"
	"errors"
	"strconv"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"

	"github.com/google/uuid"
)

const officialPageSize = 30

var ErrInvalidVerificationBatch = errors.New("请提交同一彩种、期号跨度不超过 30 期的开奖记录")

type VerificationBatch struct {
	ApplyOfficial bool        `json:"applyOfficial,omitempty"`
	IDs           []uuid.UUID `json:"ids"`
}

type OutcomeConflict struct {
	LotteryCode string          `json:"lotteryCode"`
	Issue       string          `json:"issue"`
	Trial       *OfficialTicket `json:"trial"`
}

type VerificationCounts struct {
	Conflicts        []OutcomeConflict `json:"conflicts,omitempty"`
	WinningConflicts int               `json:"winningConflicts"`
	AmountConflicts  int               `json:"amountConflicts"`
	Won              int               `json:"won"`
	NotWon           int               `json:"notWon"`
	BonusPending     int               `json:"bonusPending"`
	Supplemented     int               `json:"supplemented"`
	Applied          int               `json:"applied"`
	Corrected        int               `json:"corrected"`
	NotApplied       int               `json:"notApplied"`
	Matched          int               `json:"matched"`
	Mismatch         int               `json:"mismatch"`
	Partial          int               `json:"partial"`
	Unavailable      int               `json:"unavailable"`
	Skipped          int               `json:"skipped"`
}

func sameOfficialPage(start, end string) bool {
	if !validOfficialIssue(start) || !validOfficialIssue(end) || start[:4] != end[:4] {
		return false
	}
	first, _ := strconv.Atoi(start)
	last, _ := strconv.Atoi(end)
	return first <= last && last-first < officialPageSize
}

// 先固定筛选结果，避免核对后记录移出“待核对”列表导致分页漏项。
func PlanVerificationBatches(options DrawQueryOptions) ([]VerificationBatch, error) {
	var draws []model.DrawResult
	query := applyDrawFilters(db.DB.Model(&model.DrawResult{}), options)
	if options.MismatchOnly {
		matches, err := findHistoryMismatches(TicketQueryOptions{UserID: options.UserID, LotteryCode: options.LotteryCode, Status: options.TicketStatus})
		if err != nil {
			return nil, err
		}
		query = query.Where("id IN ?", matches.drawIDs)
	} else if options.PurchasedOnly {
		owner, err := parseRequiredUserID(options.UserID)
		if err != nil {
			return nil, err
		}
		// 购买历史按当前账号、彩种及票据状态筛选。同一期多张票只查一次，兼容大乐透短期号。
		tickets := db.DB.Model(&model.Ticket{}).Select("1").Where("tickets.user_id = ? AND tickets.lottery_code = draw_results.lottery_code", owner).
			Where("tickets.issue = draw_results.issue OR (tickets.lottery_code = 'dlt' AND ('20' || tickets.issue = draw_results.issue OR tickets.issue = '20' || draw_results.issue))")
		if options.TicketStatus != "" {
			tickets = tickets.Where("tickets.status = ?", options.TicketStatus)
		}
		query = query.Where("EXISTS (?)", tickets)
	}
	err := query.Select("id", "lottery_code", "issue", "draw_date").
		Where("lottery_code IN ?", []string{"ssq", "dlt"}).
		Order("lottery_code, draw_date ASC, issue ASC").Find(&draws).Error
	if err != nil {
		return nil, err
	}
	batches := []VerificationBatch{}
	var code, start string
	var lastDate time.Time
	for _, draw := range draws {
		issue := normalizeIssueByCode(draw.LotteryCode, draw.Issue)
		if !validOfficialIssue(issue) {
			continue
		}
		// 福彩按日期查询，两个月最多 27 期。体彩按期号查询，留出休市偏移的余量。
		date := normalizeDateOnly(draw.DrawDate)
		split := date.Before(lastDate) || lastDate.AddDate(0, 0, 60).Before(date)
		if code == "dlt" && !draw.DrawDate.IsZero() && len(batches) > 0 && len(batches[len(batches)-1].IDs) >= 20 {
			split = true
		}
		if len(batches) == 0 || split || draw.LotteryCode != code || !sameOfficialPage(start, issue) || len(batches[len(batches)-1].IDs) == officialPageSize {
			code, start, lastDate = draw.LotteryCode, issue, date
			batches = append(batches, VerificationBatch{})
		}
		current := &batches[len(batches)-1]
		current.IDs = append(current.IDs, draw.Id)
	}
	return batches, nil
}

// 每批只请求一次官网，按日期从早到晚处理连续错期。
func VerifyDrawBatch(ctx context.Context, batch VerificationBatch, userID string) (*VerificationCounts, error) {
	if batch.ApplyOfficial {
		if _, err := parseRequiredUserID(userID); err != nil {
			return nil, ErrInvalidVerificationBatch
		}
	}
	if len(batch.IDs) == 0 || len(batch.IDs) > officialPageSize {
		return nil, ErrInvalidVerificationBatch
	}
	var draws []model.DrawResult
	if err := db.DB.Preload("PrizeDetails").Where("id IN ?", batch.IDs).Order("draw_date ASC, issue ASC").Find(&draws).Error; err != nil {
		return nil, err
	}
	if len(draws) != len(batch.IDs) {
		return nil, ErrInvalidVerificationBatch
	}
	counts := &VerificationCounts{}
	code := draws[0].LotteryCode
	if code != "ssq" && code != "dlt" {
		return nil, ErrInvalidVerificationBatch
	}
	var start, end string
	pending := make([]*model.DrawResult, 0, len(draws))
	for index := range draws {
		draw := &draws[index]
		issue := normalizeIssueByCode(code, draw.Issue)
		if draw.LotteryCode != code || !validOfficialIssue(issue) {
			return nil, ErrInvalidVerificationBatch
		}
		if !batch.ApplyOfficial && draw.VerificationStatus == verificationMatched {
			counts.Skipped++
			continue
		}
		if start == "" || issue < start {
			start = issue
		}
		if issue > end {
			end = issue
		}
		pending = append(pending, draw)
	}
	if len(pending) == 0 {
		return counts, nil
	}
	if !sameOfficialPage(start, end) {
		return nil, ErrInvalidVerificationBatch
	}
	attempted := time.Now()
	page, fetchErr := fetchVerificationBatch(ctx, code, start, end, pending)
	if errors.Is(fetchErr, ErrInvalidVerificationBatch) {
		return nil, fetchErr
	}
	for _, draw := range pending {
		var official *model.OfficialDraw
		err := fetchErr
		if err == nil {
			official, err = page.lookup(*draw)
		}
		if saveErr := recordVerification(draw, attempted, official, err); saveErr != nil {
			if errors.Is(saveErr, errVerificationChanged) || errors.Is(saveErr, errHistoryConflict) {
				counts.Skipped++
				continue
			}
			return nil, saveErr
		}
		if batch.ApplyOfficial && draw.VerificationStatus != verificationUnavailable {
			if applyErr := applyBatchResult(userID, draw, counts); applyErr != nil {
				return nil, applyErr
			}
		}
		switch draw.VerificationStatus {
		case verificationMatched:
			if err != nil {
				counts.Unavailable++
			} else if len(draw.Official.SupplementedPrizes) > 0 {
				counts.Supplemented++
			} else {
				counts.Matched++
			}
		case verificationMismatch:
			counts.Mismatch++
		case verificationPartial:
			if err == nil {
				counts.Partial++
			} else {
				counts.Unavailable++
			}
		default:
			counts.Unavailable++
		}
	}
	return counts, nil
}

// 没有可用奖金、公告过期或仍然冲突时，只记录未应用，不妨碍余下期次。
func applyBatchResult(userID string, draw *model.DrawResult, counts *VerificationCounts) error {
	current := draw.Official
	if current == nil || current.RefreshFailed {
		counts.NotApplied++
		return nil
	}
	if len(current.Prizes) == 0 {
		return countUnsettledOutcome(userID, draw, counts)
	}
	result, err := SetIssueSettlement(userID, draw.Id, SettlementRequest{
		Source: "official", CheckedAt: &current.CheckedAt, CorrectedIssue: current.CorrectedIssue,
	})
	if errors.Is(err, errMissingBonus) {
		return countUnsettledOutcome(userID, draw, counts)
	}
	if errors.Is(err, ErrSettlementConflict) || isUniqueConstraintError(err) {
		counts.NotApplied++
		return nil
	}
	if err != nil {
		return err
	}
	counts.Applied++
	if outcome := result.Draw.MyResult; outcome != nil && outcome.TicketCount > 0 {
		counts.recordConflict(result.Draw)
		if outcome.WonCount > 0 {
			counts.Won++
		} else if outcome.PendingCount == 0 {
			counts.NotWon++
		}
	}
	if current.CorrectedIssue != "" {
		counts.Corrected++
	}
	return nil
}

// 结算因缺奖金回滚时，仍按官方号码统计是否命中，不把未知奖金计成零元。
func countUnsettledOutcome(userID string, draw *model.DrawResult, counts *VerificationCounts) error {
	counts.NotApplied++
	item := buildDrawHistoryItem(*draw)
	if err := attachSingleOutcome(db.DB, userID, &item); err != nil {
		return err
	}
	if trial := item.MyResult.Official; trial != nil {
		counts.recordConflict(item)
		if trial.IsWinning {
			counts.Won++
			if trial.PrizeAmount == nil {
				counts.BonusPending++
			}
		} else {
			counts.NotWon++
		}
	}
	return nil
}

// 同一期有多种差异时优先统计是否中奖的分歧，避免重复计数。
func (counts *VerificationCounts) recordConflict(item DrawHistoryItem) {
	trial := item.MyResult.Official
	if trial == nil || !trial.Different {
		return
	}
	counts.Conflicts = append(counts.Conflicts, OutcomeConflict{LotteryCode: item.LotteryCode, Issue: item.Issue, Trial: trial})
	if trial.WinningDifferent {
		counts.WinningConflicts++
	} else if trial.AmountDifferent {
		counts.AmountConflicts++
	}
}

func fetchVerificationBatch(ctx context.Context, code, start, end string, draws []*model.DrawResult) (officialPage, error) {
	if draws[0].DrawDate.IsZero() {
		return fetchOfficialPage(ctx, code, start, end)
	}
	if code == "dlt" {
		start, end = sportsWindow(start, end)
		return fetchOfficialPage(ctx, code, start, end)
	}
	first := normalizeDateOnly(draws[0].DrawDate)
	last := first
	for _, draw := range draws[1:] {
		date := normalizeDateOnly(draw.DrawDate)
		if date.Before(first) {
			first = date
		}
		if date.After(last) {
			last = date
		}
	}
	if last.After(first.AddDate(0, 0, 60)) {
		return nil, ErrInvalidVerificationBatch
	}
	return fetchWelfareDates(ctx, first.Format(time.DateOnly), last.Format(time.DateOnly))
}
