package lottery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"strings"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"
	"go-fiber-starter/pkg/logger"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	verificationMatched     = "matched"
	verificationMismatch    = "mismatch"
	verificationPartial     = "partial"
	verificationUnavailable = "unavailable"
)

var prizeParentheses = strings.NewReplacer("（", "(", "）", ")")

func officialPrizeName(name string) string {
	switch name {
	case "7":
		return "七等奖"
	case "8":
		return "八等奖"
	case "9":
		return "九等奖"
	}
	return prizeParentheses.Replace(normalizePrizeName(name))
}

func providerIssue(draw model.DrawResult) string {
	var payload map[string]any
	if json.Unmarshal([]byte(draw.RawPayload), &payload) != nil {
		return ""
	}
	issue := normalizeIssueByCode(draw.LotteryCode, extractString(payload, "issueno", "issue"))
	if !validOfficialIssue(issue) {
		return ""
	}
	return issue
}

func issueConflict(draw model.DrawResult) string {
	if issue := providerIssue(draw); issue != "" && issue != normalizeIssueByCode(draw.LotteryCode, draw.Issue) {
		return fmt.Sprintf("本地期号 %s 与极速数据原始期号 %s 不同。", draw.Issue, issue)
	}
	return ""
}

func compareOfficial(draw model.DrawResult, official *model.OfficialDraw) string {
	official.Differences = []string{}
	difference := func(message string) { official.Differences = append(official.Differences, message) }
	if official.CorrectedIssue != "" {
		difference("官方期号为 " + official.CorrectedIssue + "，尚未应用更正。")
	} else if conflict := issueConflict(draw); conflict != "" {
		difference(conflict)
	}
	if formatNumbers(parseCSVNumbers(draw.RedNumbers)) != official.RedNumbers || formatNumbers(parseCSVNumbers(draw.BlueNumbers)) != official.BlueNumbers {
		difference("开奖号码不同")
	}
	numbersMatch := len(official.Differences) == 0
	levels := make(map[string]model.DrawPrize)
	for _, prize := range draw.PrizeDetails {
		name := officialPrizeName(strings.TrimSpace(prize.PrizeName))
		levels[name] = prize
	}
	missing := []string{}
	for name, prize := range official.Prizes {
		local, ok := levels[name]
		if !ok {
			missing = append(missing, name)
			continue
		}
		if local.WinnerCount != prize.WinnerCount || math.Round(local.SingleBonus*100) != math.Round(prize.SingleBonus*100) {
			difference(fmt.Sprintf("%s · 接口 %d 注 / %.2f 元，官方 %d 注 / %.0f 元", name, local.WinnerCount, local.SingleBonus, prize.WinnerCount, prize.SingleBonus))
		}
	}
	// 两边奖级集合不同时只能确认公共部分，不应显示全部一致。
	var unverified []string
	for name := range levels {
		if _, ok := official.Prizes[name]; !ok {
			if name == "" {
				name = "未命名奖级"
			}
			unverified = append(unverified, name)
		}
	}
	slices.Sort(official.Differences)
	mismatch := len(official.Differences) > 0
	if len(unverified) > 0 {
		slices.Sort(unverified)
		difference("官方常规奖级未覆盖：" + strings.Join(unverified, "、"))
	}
	if len(missing) > 0 {
		slices.SortFunc(missing, comparePrizeNames)
		difference("接口缺少奖级：" + strings.Join(missing, "、"))
	}
	expected := 6
	if draw.LotteryCode == "dlt" {
		expected = 7
		issue := normalizeIssueByCode("dlt", draw.Issue)
		if issue < "2019019" {
			difference("早期大乐透仅核对开奖号码和已公布奖级，未复算票据")
			expected = 0
		} else if issue < "2026014" {
			expected = 9
		}
	}
	for _, name := range []string{"一等奖", "二等奖", "三等奖", "四等奖", "五等奖", "六等奖", "七等奖", "八等奖", "九等奖"}[:expected] {
		if _, ok := official.Prizes[name]; !ok {
			difference("官方奖级明细不完整")
			break
		}
	}
	official.PrizeOnlyDifference = numbersMatch && len(official.Differences) > 0
	if mismatch {
		return verificationMismatch
	}
	if len(official.Differences) > 0 {
		return verificationPartial
	}
	return verificationMatched
}

func VerifyDraw(ctx context.Context, id uuid.UUID) (*DrawHistoryItem, error) {
	var draw model.DrawResult
	if err := db.DB.Preload("PrizeDetails").First(&draw, "id = ?", id).Error; err != nil {
		return nil, err
	}
	if err := verifyOfficial(ctx, &draw); err != nil {
		return nil, err
	}
	item := buildDrawHistoryItem(draw)
	return &item, nil
}

func verifyOfficial(ctx context.Context, draw *model.DrawResult) error {
	attempted := time.Now()
	official, err := fetchOfficialDraw(ctx, *draw)
	return recordVerification(draw, attempted, official, err)
}

func isOfficialIssueConflict(err error) bool {
	var conflict officialIssueConflict
	return errors.As(err, &conflict)
}

func verificationFailure(draw model.DrawResult, err error) string {
	var networkError net.Error
	switch {
	case isOfficialIssueConflict(err):
		return err.Error()
	case errors.Is(err, errNoOfficialIssue):
		if conflict := issueConflict(draw); conflict != "" {
			return conflict + "官网未返回本地期号的公告。请核实票面期号后按原始期号同步，未跨期判奖。"
		}
		return fmt.Sprintf("官网未查到第 %s 期公告，请核实期号或稍后重试。", draw.Issue)
	case errors.As(err, &networkError):
		if networkError.Timeout() {
			return "服务器访问官网超时，请稍后重试。"
		}
		return "服务器无法连接官网，请稍后重试。"
	default:
		return "官网未返回可用的开奖数据，请稍后重试。"
	}
}

var errVerificationChanged = errors.New("开奖记录已更新，请重新核对")

func recordVerification(draw *model.DrawResult, attempted time.Time, official *model.OfficialDraw, err error) error {
	previous := draw.Official
	draw.VerificationMessage = ""
	var proposal issueProposal
	if errors.As(err, &proposal) {
		draw.Official = &proposal.official
		draw.VerificationStatus = compareOfficial(*draw, draw.Official)
		draw.VerificationMessage = proposal.Error()
	} else if err == nil {
		draw.Official = official
		draw.VerificationStatus = compareAndComplete(*draw, official)
	} else {
		draw.VerificationMessage = verificationFailure(*draw, err)
		// 短时不可用不能清除已有的差异，保留上次快照及核对时间。
		if draw.Official != nil {
			draw.Official.RefreshFailed = true
		} else {
			draw.VerificationStatus = verificationUnavailable
		}
		if isOfficialIssueConflict(err) || (errors.Is(err, errNoOfficialIssue) && issueConflict(*draw) != "") {
			draw.VerificationStatus = verificationMismatch
		}
		logger.Warn("官方核对失败 %s %s: %v", draw.LotteryCode, draw.Issue, err)
	}
	draw.VerificationAttempt = &attempted
	// 网络请求期间主数据可能重新同步，过期结果不得写回。
	return db.DB.Transaction(func(tx *gorm.DB) error {
		// SQLite 旧记录的时区、精度可能不同。事务内重新读取时间值，避免按字符串比较。
		var latest model.DrawResult
		readErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("updated_at", "verification_attempt", "issue", "lottery_code", "draw_date", "red_numbers", "blue_numbers").First(&latest, "id = ?", draw.Id).Error
		if errors.Is(readErr, gorm.ErrRecordNotFound) {
			return errVerificationChanged
		}
		if readErr != nil {
			return readErr
		}
		if !latest.UpdatedAt.Equal(draw.UpdatedAt) || latest.Issue != draw.Issue || latest.LotteryCode != draw.LotteryCode ||
			!latest.DrawDate.Equal(draw.DrawDate) || latest.RedNumbers != draw.RedNumbers || latest.BlueNumbers != draw.BlueNumbers ||
			(latest.VerificationAttempt != nil && !latest.VerificationAttempt.Before(attempted)) {
			return errVerificationChanged
		}
		result := tx.Model(draw).
			Select("Official", "VerificationStatus", "VerificationAttempt", "VerificationMessage").UpdateColumns(draw)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errVerificationChanged
		}
		if needsPrizeRecalculation(previous, draw.Official) {
			return recalculateHistory(tx, draw.LotteryCode, draw.Issue)
		}
		return nil
	})
}

func syncedDrawItem(code, issue string) *DrawHistoryItem {
	if issue == "" || (code != "ssq" && code != "dlt") {
		return nil
	}
	draw, err := findSettlementDraw(code, issue)
	if err != nil {
		logger.Warn("读取同步后的开奖记录失败 %s %s: %v", code, issue, err)
		return nil
	}
	item := buildDrawHistoryItem(*draw)
	return &item
}

func verifyScheduledDraw(ctx context.Context, code string, now time.Time) error {
	definition, err := GetDefinition(code)
	if err != nil {
		return err
	}
	schedule, err := parseDrawSchedule(definition)
	if err != nil {
		return err
	}
	// 用开奖时间划分核对日期，自定义补偿时点也只查前一天，不回扫旧期。
	start := normalizeDateOnly(now)
	if now.Before(schedule.atDate(now)) {
		start = start.AddDate(0, 0, -1)
	}

	if marketClosed(start) {
		return nil
	}
	// 极速补偿会清空上次请求时间，但若已有明确结论，应保留结论并跳过官网请求。
	var draws []model.DrawResult
	err = db.DB.Preload("PrizeDetails").Where("lottery_code = ?", code).
		Where("draw_date >= ? AND draw_date < ?", start, start.AddDate(0, 0, 1)).
		Where("verification_status IS NULL OR verification_status IN ?", []string{"", verificationPartial, verificationUnavailable}).
		Order("draw_date DESC, issue DESC").Limit(1).Find(&draws).Error
	if err != nil || len(draws) == 0 {
		return err
	}
	return verifyOfficial(ctx, &draws[0])
}
