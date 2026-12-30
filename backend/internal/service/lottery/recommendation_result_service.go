package lottery

import (
	"context"
	"fmt"
	"time"

	model "go-fiber-starter/internal/model/lottery"
	"go-fiber-starter/pkg/db"

	"gorm.io/gorm"
)

func RecheckRecommendation(ctx context.Context, code string, recommendationID string, userID string) (*RecommendationDetail, error) {
	recommendation := model.Recommendation{}
	if err := currentUserScope(db.DB.Preload("Entries"), userID).First(&recommendation, "id = ? AND lottery_code = ?", recommendationID, code).Error; err != nil {
		return nil, err
	}

	issue := normalizeIssueByCode(recommendation.LotteryCode, recommendation.Issue)
	if issue == "" {
		return nil, fmt.Errorf("推荐期号不能为空")
	}
	if issue != recommendation.Issue {
		recommendation.Issue = issue
		if err := db.DB.Omit("Entries").Save(&recommendation).Error; err != nil {
			return nil, err
		}
	}

	if err := findRecommendationSettlementDraw(recommendation.LotteryCode, issue, &model.DrawResult{}); err != nil {
		if _, syncErr := SyncLatestDraw(ctx, recommendation.LotteryCode, issue); syncErr != nil {
			return buildRecommendationDetail(recommendation, userID)
		}
	}
	if err := EvaluateRecommendationsByIssue(recommendation.LotteryCode, issue); err != nil {
		return nil, err
	}
	return GetRecommendationDetail(recommendation.LotteryCode, recommendation.Id.String(), userID)
}

func EvaluateRecommendationsByIssue(code string, issue string) error {
	recommendations := make([]model.Recommendation, 0)
	if err := db.DB.Preload("Entries").Where("lottery_code = ? AND issue IN ?", code, issueAliases(code, issue)).Find(&recommendations).Error; err != nil {
		return err
	}
	if len(recommendations) == 0 {
		return nil
	}

	draw := model.DrawResult{}
	if err := findRecommendationSettlementDraw(code, issue, &draw); err != nil {
		if _, syncErr := SyncLatestDraw(context.Background(), code, issue); syncErr == nil {
			if retryErr := findRecommendationSettlementDraw(code, issue, &draw); retryErr == nil {
				return evaluateRecommendationsWithDraw(recommendations, draw)
			}
		}
		return nil
	}
	return evaluateRecommendationsWithDraw(recommendations, draw)
}

func evaluateRecommendationsWithDraw(recommendations []model.Recommendation, draw model.DrawResult) error {
	for _, recommendation := range recommendations {
		err := db.DB.Transaction(func(tx *gorm.DB) error {
			current, err := lockedDraw(tx, draw.Id)
			if err != nil {
				return err
			}
			selected, err := selectedOfficial(tx, recommendation.UserID, current.LotteryCode, current.Issue)
			if err != nil {
				return err
			}
			return settleRecommendation(tx, recommendation, newSettlementJudge(current, selected))
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func settleRecommendation(tx *gorm.DB, recommendation model.Recommendation, judge settlementJudge) error {
	total := 0.0
	for _, entry := range recommendation.Entries {
		result, err := judge(entry.RedNumbers, entry.BlueNumbers, false)
		if err != nil {
			return err
		}
		entry.IsWinning = result.IsWinning
		entry.PrizeName = result.PrizeName
		entry.PrizeAmount = result.PrizeAmount
		entry.MatchSummary = result.MatchSummary
		total += result.PrizeAmount
		if err := tx.Model(&entry).Select("IsWinning", "PrizeName", "PrizeAmount", "MatchSummary").Updates(&entry).Error; err != nil {
			return err
		}
	}
	checked := time.Now()
	recommendation.CheckedAt = &checked
	recommendation.PrizeAmount = total
	return tx.Model(&recommendation).Select("CheckedAt", "PrizeAmount").Updates(&recommendation).Error
}

func findRecommendationSettlementDraw(code string, issue string, draw *model.DrawResult) error {
	items := make([]model.DrawResult, 0)
	if err := db.DB.Preload("PrizeDetails").
		Where("lottery_code = ? AND issue IN ?", code, issueAliases(code, issue)).
		Order("created_at desc").
		Find(&items).Error; err != nil {
		return err
	}
	for _, item := range items {
		*draw = item
		return nil
	}
	return gorm.ErrRecordNotFound
}

func resetRecommendationsPendingByIssueWithDB(tx *gorm.DB, code string, issue string) error {
	recommendations := make([]model.Recommendation, 0)
	if err := tx.Where("lottery_code = ? AND issue IN ?", code, issueAliases(code, issue)).Find(&recommendations).Error; err != nil {
		return err
	}

	for _, recommendation := range recommendations {
		if err := resetRecommendationPending(tx, recommendation); err != nil {
			return err
		}
	}
	return nil
}

func resetRecommendationPending(tx *gorm.DB, recommendation model.Recommendation) error {
	if err := tx.Model(&model.RecommendationEntry{}).
		Where("recommendation_id = ?", recommendation.Id).
		Updates(map[string]any{
			"is_winning":    false,
			"prize_name":    "",
			"prize_amount":  0,
			"match_summary": "待开奖",
		}).Error; err != nil {
		return err
	}
	return tx.Model(&recommendation).Updates(map[string]any{
		"checked_at":   nil,
		"prize_amount": 0,
	}).Error
}
