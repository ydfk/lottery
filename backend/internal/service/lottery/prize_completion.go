package lottery

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/logger"
	"gorm.io/gorm"
)

// 极速原始奖级始终独立保存。仅当同一期号码一致、所有已有奖级一致、官方常规奖级齐全时补缺。
func compareAndComplete(draw model.DrawResult, official *model.OfficialDraw) string {
	official.SupplementedPrizes = nil
	status := compareOfficial(draw, official)
	if status != verificationPartial || official.RefreshFailed || !validOfficialIssue(normalizeIssueByCode(draw.LotteryCode, draw.Issue)) {
		return status
	}
	present := make(map[string]bool, len(draw.PrizeDetails))
	for _, prize := range draw.PrizeDetails {
		present[officialPrizeName(strings.TrimSpace(prize.PrizeName))] = true
	}
	// 通过补齐后的第二次完整比对拦截官方缺项、未知奖级及早期规则。
	for name := range official.Prizes {
		if !present[name] {
			official.SupplementedPrizes = append(official.SupplementedPrizes, name)
		}
	}
	if len(official.SupplementedPrizes) == 0 {
		return status
	}
	slices.SortFunc(official.SupplementedPrizes, comparePrizeNames)
	draw.Official = official
	draw.PrizeDetails = completedPrizes(draw)
	check := *official
	if compareOfficial(draw, &check) != verificationMatched {
		official.SupplementedPrizes = nil
		return status
	}
	official.Differences = []string{}
	official.PrizeOnlyDifference = false
	return verificationMatched
}

func comparePrizeNames(a, b string) int {
	const levels = "一二三四五六七八九"
	rank := func(name string) int {
		if name != "" {
			if i := strings.IndexRune(levels, []rune(name)[0]); i >= 0 {
				return i
			}
		}
		return len(levels)
	}
	if order := rank(a) - rank(b); order != 0 {
		return order
	}
	return strings.Compare(a, b)
}

func completedPrizes(draw model.DrawResult) []model.DrawPrize {
	if draw.Official == nil || len(draw.Official.SupplementedPrizes) == 0 || draw.Official.RefreshFailed || draw.Official.CorrectedIssue != "" {
		return draw.PrizeDetails
	}
	prizes := slices.Clone(draw.PrizeDetails)
	for _, name := range draw.Official.SupplementedPrizes {
		level, ok := draw.Official.Prizes[name]
		if !ok {
			continue
		}
		prize := model.DrawPrize{DrawResultID: draw.Id, PrizeName: name, PrizeRule: "官方补全", SingleBonus: level.SingleBonus, WinnerCount: level.WinnerCount}
		prize.Id = uuid.NewSHA1(draw.Id, []byte(name))
		prizes = append(prizes, prize)
	}
	slices.SortStableFunc(prizes, func(a, b model.DrawPrize) int { return comparePrizeNames(a.PrizeName, b.PrizeName) })
	return prizes
}

func needsPrizeRecalculation(previous, current *model.OfficialDraw) bool {
	return current != nil && !current.RefreshFailed && len(current.SupplementedPrizes) > 0 &&
		(previous == nil || previous.RefreshFailed || !slices.Equal(previous.SupplementedPrizes, current.SupplementedPrizes) ||
			!maps.Equal(previous.Prizes, current.Prizes))
}

// 旧版本已保存完整公告的记录在启动时就地补全，不重复访问官网。
func completeStoredPrizes(tx *gorm.DB, code string) error {
	if code != "ssq" && code != "dlt" {
		return nil
	}
	var draws []model.DrawResult
	if err := tx.Preload("PrizeDetails").Where("lottery_code = ? AND verification_status = ? AND official IS NOT NULL", code, verificationPartial).Find(&draws).Error; err != nil {
		return err
	}
	completed := 0
	for _, draw := range draws {
		if draw.Official == nil || draw.Official.RefreshFailed || compareAndComplete(draw, draw.Official) != verificationMatched || len(draw.Official.SupplementedPrizes) == 0 {
			continue
		}
		draw.VerificationStatus = verificationMatched
		draw.VerificationMessage = ""
		// 旧库可能同时保有大乐透长、短期号。单期冲突时回退该期，其他期继续补全。
		err := tx.Transaction(func(step *gorm.DB) error {
			if err := step.Model(&draw).Select("Official", "VerificationStatus", "VerificationMessage").UpdateColumns(&draw).Error; err != nil {
				return err
			}
			return recalculateHistory(step, code, draw.Issue)
		})
		if errors.Is(err, errHistoryConflict) {
			logger.Warn("%s %s 开奖记录冲突，已跳过奖级补全", code, draw.Issue)
			continue
		}
		if err != nil {
			return err
		}
		completed++
	}
	if len(draws) > 0 {
		logger.Info("%s 历史奖级检查 %d 期，按已有公告补全并重算 %d 期，剩余 %d 期", code, len(draws), completed, len(draws)-completed)
	}
	return nil
}
